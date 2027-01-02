package sshproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
)

const (
	agentDirectoryDepth   = 3
	agentDirectoryEntries = 512
	agentLogMinutes       = 10
	// Reserve half the transfer allowance to verify the same file revision.
	agentSnapshotBytes = MaxDiagnosticOutputBytes / 2
)

func validAgentPath(name string) bool {
	return path.IsAbs(name) && path.Clean(name) == name && len(name) <= 4096 && utf8.ValidString(name) &&
		!strings.ContainsFunc(name, func(r rune) bool {
			return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
		})
}

// Only fixed commands reach exec. Paths are used locally for mount matching
// or as literal SFTP fields, never interpolated into shell input.
func agentFileCommand(name string) string {
	switch name {
	case "filesystem":
		return "LC_ALL=C /bin/df -Pk && LC_ALL=C /bin/df -Pi"
	case "directory":
		// Include bind mounts and pseudo filesystems when identifying boundaries.
		return "LC_ALL=C /bin/df -aPk"
	default:
		return ""
	}
}

func agentFileChecks(scope AgentScope) ([]AgentCheck, error) {
	for _, name := range []string{scope.Path, scope.LogPath, scope.ConfigPath} {
		if name != "" && !validAgentPath(name) {
			return nil, ErrDiagnosticInvalid
		}
	}
	if scope.LogPath == "/" || scope.ConfigPath == "/" {
		return nil, ErrDiagnosticInvalid
	}
	var checks []AgentCheck
	if scope.Path != "" {
		checks = append(checks, AgentCheck{
			Name: "filesystem", Description: "Match the approved path to a mount and check both block and inode use.",
			Operation: fmt.Sprintf("%s · %q", agentFileCommand("filesystem"), scope.Path),
		}, AgentCheck{
			Name: "directory", Description: "Rank apparent file sizes under the approved directory without crossing mounts or following links.",
			Operation: fmt.Sprintf("%s · SFTP LIST %q (depth %d, %d entries)", agentFileCommand("directory"), scope.Path, agentDirectoryDepth, agentDirectoryEntries),
		})
	}
	if scope.LogPath != "" {
		checks = append(checks, AgentCheck{
			Name: "log", Description: "Count HTTP 502 responses over the last ten minutes and identify a unique local upstream and service if present.",
			Operation: fmt.Sprintf("SFTP READ %q (last %d min, tail %d B × 2)", scope.LogPath, agentLogMinutes, agentSnapshotBytes),
		})
	}
	if scope.ConfigPath != "" {
		checks = append(checks, AgentCheck{
			Name: "config", Description: "Identify a local upstream port in the approved Nginx configuration and check its service association.",
			Operation: fmt.Sprintf("SFTP READ %q (max %d B × 2)", scope.ConfigPath, agentSnapshotBytes),
		})
	}
	return checks, nil
}

// Each packet in these read-only operations is one write. Recheck the task
// after every asynchronous reply, including between file open and data read.
type agentSFTPStream struct {
	io.Reader
	ctx       context.Context
	writer    io.Writer
	validate  func() error
	remaining int
}

func (s *agentSFTPStream) Write(data []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	if s.remaining == 0 {
		return 0, ErrDiagnosticUnavailable
	}
	if err := s.validate(); err != nil {
		return 0, err
	}
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	s.remaining--
	return s.writer.Write(data)
}

func (s *LiveSession) runAgentFileCheck(ctx context.Context, scope AgentScope, name string, validate func() error) (DiagnosticResult, bool) {
	var mounts map[string]agentMount
	var submitted bool
	if command := agentFileCommand(name); command != "" {
		out, sent := s.runCheckedCommand(ctx, command, ctx, validate)
		submitted = sent
		if out.Err != nil {
			deadline, _ := ctx.Deadline()
			result := diagnosticOutcome(ctx, deadline, out, sent)
			result.Output = ""
			return result, submitted
		}
		if out.Truncated {
			return diagnosticFailure("unavailable", ErrDiagnosticUnavailable), submitted
		}
		if name == "filesystem" {
			return agentFilesystem(scope.Path, out.Output), submitted
		}
		var err error
		mounts, err = agentMountTable(out.Output, false)
		if err != nil {
			return diagnosticFailure("unavailable", err), submitted
		}
	}
	var event, remote string
	switch name {
	case "directory":
		event, remote = "SFTP_LIST", scope.Path
	case "log":
		event, remote = "SFTP_DOWNLOAD", scope.LogPath
	case "config":
		event, remote = "SFTP_DOWNLOAD", scope.ConfigPath
	default:
		return diagnosticFailure("invalid", ErrDiagnosticInvalid), submitted
	}
	// withSFTP can return before a stalled operation drains. Only consume a
	// published snapshot on successful completion of the operation and audit.
	snapshots := make(chan DiagnosticResult, 1)
	err := s.auditSFTP(ctx, event, remote, "", "", nil, func(meter *transferMeter) error {
		if err := validate(); err != nil {
			return err
		}
		submitted = true
		return s.withSFTP(ctx, func(ctx context.Context, access *sftpAccess) error {
			p := access.client
			p.stream = &agentSFTPStream{
				Reader: io.LimitReader(p.stream, 2<<20), writer: p.stream,
				ctx: ctx, remaining: 1024, validate: validate,
			}
			var result DiagnosticResult
			var err error
			if name == "directory" {
				result, err = agentDirectory(ctx, p, remote, mounts)
			} else {
				result, err = agentFileSnapshot(ctx, p, remote, scope.Service, name, meter)
			}
			if err != nil {
				return err
			}
			if err := validate(); err != nil {
				return err
			}
			snapshots <- result
			return ctx.Err()
		})
	})
	if err != nil {
		return agentFileFailure(ctx, err), submitted
	}
	return <-snapshots, submitted
}

// Keep failures useful in local evidence without disclosing server-provided
// messages, file contents, or arbitrary status text to the model.
func agentFileFailure(ctx context.Context, err error) DiagnosticResult {
	deadline, _ := ctx.Deadline()
	result := diagnosticBeforeExec(ctx, deadline, err)
	result.AuditError = errors.Is(err, errBeginSFTPAudit) || errors.Is(err, errFinishSFTPAudit)
	if result.Status != "failed" || result.AuditError {
		return result
	}
	switch {
	case errors.Is(err, sshfx.StatusPermissionDenied):
		result.Output = "SFTP: permission denied"
	case errors.Is(err, ErrRemoteTextChanged), errors.Is(err, errTransferSizeChanged):
		result.Output = "SFTP: file changed during inspection"
		result.Err = ErrRemoteTextChanged
	case errors.Is(err, sshfx.StatusNoSuchFile):
		result.Output = "SFTP: file not found"
	case errors.Is(err, ErrRemoteTextUnsupported):
		result.Output = "SFTP: unsupported file type, encoding or size"
	case errors.Is(err, ErrSFTPBusy):
		result.Output = "SFTP: channel busy"
	}
	return result
}
