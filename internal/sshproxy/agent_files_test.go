package sshproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
	"golang.org/x/crypto/ssh"
)

const agentDFBlocks = `Filesystem 1024-blocks Used Available Capacity Mounted on
/dev/root 2000 200 1800 10% /
/dev/data 1000 600 400 60% /var
`

const agentDFNodes = `Filesystem Inodes IUsed IFree IUse% Mounted on
/dev/root 2000 400 1600 20% /
/dev/data 1000 1000 0 100% /var
`

const agentConfigExample = `upstream site {
    server 127.0.0.1:8001; # service=api-a
    server 127.0.0.1:8002; # service=api-b
}
# unrelated config content
`

func TestAgentFilesystemChecks(t *testing.T) {
	for _, invalid := range []string{"relative", "/tmp//a", "/tmp/../other", "/tmp/.", "/tmp/\nfile", "/tmp/\u202efile", "/tmp/\xff"} {
		if _, err := AgentChecks(AgentScope{Path: invalid}); err == nil {
			t.Errorf("accepted invalid path %q", invalid)
		}
	}
	for _, test := range []struct {
		path              string
		disk, inode, free int64
	}{
		{"/var/cache/new file", 60, 100, 0},
		{"/variable", 10, 20, 1600},
		{"/", 10, 20, 1600},
	} {
		result := agentFilesystem(test.path, agentDFBlocks+agentDFNodes)
		if result.Err != nil || result.Facts["disk_percent"] != test.disk || result.Facts["inode_percent"] != test.inode || result.Facts["inode_free"] != test.free {
			t.Errorf("wrong mount for %q: %+v", test.path, result)
		}
	}
	for _, data := range []string{
		agentDFBlocks, agentDFBlocks + strings.ReplaceAll(agentDFNodes, "/dev/data", "/dev/other"),
		agentDFBlocks + strings.ReplaceAll(agentDFNodes, "/var", "/var2"), agentDFBlocks + agentDFNodes + "invalid data",
	} {
		if result := agentFilesystem("/var/foo", data); result.Err == nil || len(result.Facts) > 0 {
			t.Fatalf("trusted incompatible tables: %+v", result)
		}
	}
}

func TestAgentFileChecksOnLiveSession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("local SFTP fixture requires POSIX absolute paths")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"storage", "nested"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	put := func(name, data string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	now := time.Now().UTC()
	log := now.Add(-11*time.Minute).Format(time.RFC3339) + " status=200\n" + now.Add(-time.Minute).Format(time.RFC3339) + " status=502 upstream=127.0.0.1:8002 service=api-b message=untrusted_log_value\n"
	scope := AgentScope{Path: dir, Service: "api-b.service", LogPath: put("storage/access.log", log), ConfigPath: put("nginx.conf", agentConfigExample)}
	put("nested/other-volume", strings.Repeat("x", 32768))
	link := filepath.Join(dir, "alias")
	if err := os.Symlink(filepath.Join(dir, "storage"), link); err != nil {
		t.Fatal(err)
	}
	serverCfg, server := diagnosticFixture(t)
	// The interactive PTY and two fixed df checks use diagnosticFixture. The
	// remaining channels run the actual SFTP protocol against the temp tree.
	intercept := server.interceptSession
	var channels, commands atomic.Int32
	server.interceptSession = func(ch ssh.NewChannel) bool { return channels.Add(1) <= 3 && intercept(ch) }
	server.run = func(ch ssh.Channel) {
		if commands.Add(1) == 1 {
			_, _ = io.WriteString(ch, agentDFBlocks+agentDFNodes)
		} else {
			_, _ = fmt.Fprintf(ch, "%s/dev/second 100 80 20 80%% %s/nested\n", agentDFBlocks, dir)
		}
		_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
	}
	server.sftpHandler = func(ch ssh.Channel) {
		instance, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(dir), sftp.ReadOnly())
		if err != nil {
			t.Error(err)
			return
		}
		_ = instance.Serve()
	}
	live, err := DialSession(t.Context(), serverCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	run := func(name string, scope AgentScope, approval DiagnosticApproval) DiagnosticResult {
		t.Helper()
		plan, err := PrepareAgentCheck(t.Context(), serverCfg.Store, serverCfg.Vault, *serverCfg.Host, scope, name)
		if err != nil {
			t.Fatal(err)
		}
		approval.SessionID = live.SessionID()
		return plan.RunDiagnostic(t.Context(), serverCfg, live, approval)
	}
	fsResult := run("filesystem", AgentScope{Path: "/var/log"}, diagnosticApproval("fs"))
	if fsResult.Status != "success" || fsResult.Facts["inode_percent"] != 100 || fsResult.Facts["disk_percent"] != 60 {
		t.Fatalf("filesystem result: %+v", fsResult)
	}
	directory := run("directory", scope, diagnosticApproval("dir"))
	if directory.Status != "success" || directory.Facts["partial"] != 1 || directory.Facts["files"] != 2 || directory.Facts["bytes"] != int64(len(log)+len(agentConfigExample)) || !strings.Contains(directory.Output, "nested mount") || !strings.Contains(directory.Output, "symlink") {
		t.Fatalf("directory result: %+v", directory)
	}
	logs := run("log", scope, diagnosticApproval("log"))
	config := run("config", scope, diagnosticApproval("config"))
	if logs.Facts["http_502"] != 1 || logs.Facts["upstream_port"] != 8002 || logs.Facts["first_502_unix"] != now.Add(-time.Minute).Unix() || config.Facts["config_port"] != 8002 {
		t.Fatalf("ports not correlated: %+v %+v", logs, config)
	}
	for _, result := range []DiagnosticResult{logs, config} {
		if result.Status != "success" || result.Facts["instance_match"] != 1 || result.AuditError || strings.Contains(result.Output, "untrusted_log_value") || strings.Contains(result.Output, "unrelated config content") {
			t.Errorf("unexpected evidence: %+v", result)
		}
	}
	for i, p := range []string{link, filepath.Join(link, "access.log"), put("oversize", strings.Repeat("x", agentSnapshotBytes+1))} {
		r := run("config", AgentScope{ConfigPath: p}, diagnosticApproval(fmt.Sprintf("reject-%d", i)))
		if r.Err == nil || len(r.Facts) != 0 || strings.Contains(r.Output, p) {
			t.Fatalf("unapproved file: %+v", r)
		}
	}
	var attempts atomic.Int32
	revoked := diagnosticApproval("revoked")
	revoked.Validate = func(ctx context.Context) error {
		if attempts.Add(1) >= 5 {
			return ErrDiagnosticInvalid
		}
		return ctx.Err()
	}
	if r := run("log", scope, revoked); r.Status != "invalid" || len(r.Facts) != 0 {
		t.Fatalf("read after revocation: %+v", r)
	}
	rows, err := serverCfg.Store.ListAuditLogs(50)
	if err != nil {
		t.Fatal(err)
	}
	var downloads int
	for _, row := range rows {
		if strings.Contains(row.Detail, "untrusted_log_value") || strings.Contains(row.Detail, "unrelated config content") {
			t.Fatal("private content reached audit")
		}
		if row.EventType == "SFTP_DOWNLOAD" && row.Result == "complete" {
			downloads++
		}
	}
	if downloads != 2 || len(server.exec) != 2 || <-server.exec != agentFileCommand("filesystem") || <-server.exec != agentFileCommand("directory") {
		t.Fatalf("unexpected SFTP or exec activity: downloads=%d", downloads)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case input := <-server.input:
		if len(input) != 0 {
			t.Fatal("agent wrote to PTY")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("PTY did not finish")
	}
}

func TestAgentDirectoryUnreadableSubtree(t *testing.T) {
	dir := batchAttrs(sshfx.ModeDir, 0)
	listed := false
	var peer pipelinePeer
	peer.respond = func(req *sshfx.RequestPacket) sshfx.Packet {
		switch packet := req.Request.(type) {
		case *sshfx.LStatPacket:
			return &sshfx.AttrsPacket{Attrs: dir}
		case *sshfx.OpenDirPacket:
			if packet.Path == "/logs/private" {
				return &sshfx.StatusPacket{StatusCode: sshfx.StatusPermissionDenied}
			}
			return &sshfx.HandlePacket{Handle: "logs"}
		case *sshfx.ReadDirPacket:
			if listed {
				return &sshfx.StatusPacket{StatusCode: sshfx.StatusEOF}
			}
			listed = true
			return &sshfx.NamePacket{Entries: []*sshfx.NameEntry{
				{Filename: "private", Attrs: dir}, {Filename: "access", Attrs: batchAttrs(sshfx.ModeRegular, 138)},
			}}
		}
		t.Fatalf("unexpected SFTP operation %T", req.Request)
		return nil
	}
	result, err := agentDirectory(t.Context(), &sftpProtocol{stream: &peer}, "/logs", map[string]agentMount{"/": {}})
	if err != nil || result.Facts["bytes"] != 138 || result.Facts["partial"] != 1 || !strings.Contains(result.Output, "unreadable directory") {
		t.Fatalf("incomplete directory: %+v, %v", result, err)
	}
}

func TestAgentFileSnapshotDetectsReplacement(t *testing.T) {
	for _, check := range []string{"config", "log"} {
		var peer pipelinePeer
		var reads int
		file := batchAttrs(sshfx.ModeRegular, 10)
		peer.respond = func(req *sshfx.RequestPacket) sshfx.Packet {
			switch p := req.Request.(type) {
			case *sshfx.LStatPacket:
				if p.Path == "/" {
					return &sshfx.AttrsPacket{Attrs: batchAttrs(sshfx.ModeDir, 0)}
				}
				return &sshfx.AttrsPacket{Attrs: file}
			case *sshfx.OpenPacket:
				return &sshfx.HandlePacket{Handle: "approved"}
			case *sshfx.FStatPacket:
				return &sshfx.AttrsPacket{Attrs: file}
			case *sshfx.ReadPacket:
				reads++
				return &sshfx.DataPacket{Data: []byte(fmt.Sprintf("revision-%d", reads))}
			}
			t.Fatalf("unexpected SFTP operation %T", req.Request)
			return nil
		}
		r, err := agentFileSnapshot(t.Context(), &sftpProtocol{stream: &peer}, "/file", "api-b", check, nil)
		if !errors.Is(err, ErrRemoteTextChanged) || len(r.Facts) > 0 || reads != 2 {
			t.Fatalf("replacement accepted: %+v, %v", r, err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		failure := agentFileFailure(ctx, err)
		cancel()
		if failure.Status != "failed" || !strings.Contains(failure.Output, "file changed") || len(failure.Facts) > 0 {
			t.Fatalf("replacement reason lost: %+v", failure)
		}
	}
}

func TestAgentLogPermissionDenied(t *testing.T) {
	var peer pipelinePeer
	peer.respond = func(req *sshfx.RequestPacket) sshfx.Packet {
		switch p := req.Request.(type) {
		case *sshfx.LStatPacket:
			if p.Path == "/" {
				return &sshfx.AttrsPacket{Attrs: batchAttrs(sshfx.ModeDir, 0)}
			}
			return &sshfx.AttrsPacket{Attrs: batchAttrs(sshfx.ModeRegular, 1024)}
		case *sshfx.OpenPacket:
			return &sshfx.StatusPacket{StatusCode: sshfx.StatusPermissionDenied, ErrorMessage: "untrusted private detail"}
		}
		t.Fatalf("unexpected SFTP request %T", req.Request)
		return nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	_, err := agentFileSnapshot(ctx, &sftpProtocol{stream: &peer}, "/access.log", "api-b", "log", nil)
	if !errors.Is(err, sshfx.StatusPermissionDenied) {
		t.Fatalf("unexpected permission error: %v", err)
	}
	failure := agentFileFailure(ctx, err)
	if failure.Status != "failed" || failure.Output != "SFTP: permission denied" || len(failure.Facts) != 0 {
		t.Fatalf("unsafe or misleading result: %+v", failure)
	}
}

func TestAgentUncertainUpstreamEvidence(t *testing.T) {
	now := time.Date(2027, 1, 2, 11, 0, 0, 0, time.UTC)
	baseline := "2027-01-02T10:48:00Z status=502 upstream=127.0.0.1:8001 service=api-a\n"
	line := "2027-01-02T10:59:00Z status=502 upstream=127.0.0.1:8002 service=api-b\n"
	for _, data := range []string{line, baseline + line + "read another file", baseline + strings.ReplaceAll(line, "api-b", "api-c"), baseline + strings.ReplaceAll(line, "127.0.0.1", "other.host"), baseline + line + strings.ReplaceAll(line, "8002", "8102")} {
		if result := agentLogEvidence(data, "api-b", now); result.Facts["instance_match"] != 0 || strings.Contains(result.Output, "read another") {
			t.Errorf("trusted log: %+v", result)
		}
	}
	access := baseline + `127.0.0.1 - - [02/Jan/2027:10:59:58 +0000] "GET / HTTP/1.1" 502 111 "-" "service=api-a" upstream_addr=127.0.0.1:8002 service=api-b`
	if result := agentLogEvidence(access, "api-b", now); result.Facts["instance_match"] != 1 || result.Facts["http_502"] != 1 {
		t.Fatalf("valid access log: %+v", result)
	}
	for _, data := range []string{strings.ReplaceAll(agentConfigExample, "api-b", "api-other"), strings.ReplaceAll(agentConfigExample, "api-a", "api-b"), "# service=api-b\nserver 127.0.0.1:8002;"} {
		if result := agentConfigEvidence(data, "api-b"); result.Facts["instance_match"] != 0 {
			t.Errorf("ambiguous upstream matched: %+v", result)
		}
	}
}
