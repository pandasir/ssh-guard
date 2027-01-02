package sshproxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
)

func agentFileSnapshot(ctx context.Context, p *sftpProtocol, name, service, check string, meter *transferMeter) (DiagnosticResult, error) {
	if err := verifyRemoteDirPath(p, path.Dir(name)); err != nil {
		return DiagnosticResult{}, err
	}
	info, err := p.lstat(name)
	if err != nil {
		return DiagnosticResult{}, err
	}
	attrs, ok := info.Sys().(*sshfx.Attributes)
	if !ok || !attrs.HasSize() || !attrs.HasACModTime() || !IsRegularTransferFile(info) || info.Size() < 1 ||
		check == "config" && info.Size() > agentSnapshotBytes {
		return DiagnosticResult{}, ErrRemoteTextUnsupported
	}
	start := max(int64(0), info.Size()-agentSnapshotBytes)
	data := make([]byte, info.Size()-start)
	defer clear(data)
	if err := readAgentRange(ctx, p, name, info, start, bytes.NewBuffer(data[:0]), meter); err != nil {
		return DiagnosticResult{}, err
	}
	// SFTP v3 reports second-resolution timestamps. Compare the bounded range
	// over a fresh handle as well, so same-size rotations invalidate the result.
	digest := sha256.Sum256(data)
	checkHash := sha256.New()
	if err := readAgentRange(ctx, p, name, info, start, checkHash, meter); err != nil {
		return DiagnosticResult{}, err
	}
	if !bytes.Equal(checkHash.Sum(nil), digest[:]) {
		return DiagnosticResult{}, ErrRemoteTextChanged
	}
	if start > 0 {
		// The tail may start halfway through a line or UTF-8 code point.
		_, data, _ = bytes.Cut(data, []byte{'\n'})
	}
	if len(data) == 0 || !validRemoteText(data) {
		return DiagnosticResult{}, ErrRemoteTextUnsupported
	}
	var result DiagnosticResult
	if check == "log" {
		result = agentLogEvidence(string(data), service, time.Now().UTC())
	} else {
		result = agentConfigEvidence(string(data), service)
	}
	result.Output = fmt.Sprintf("revision=%x mtime=%s offset=%d\n%s", digest[:8], info.ModTime().UTC().Format(time.RFC3339), info.Size()-int64(len(data)), result.Output)
	return result, nil
}

func readAgentRange(ctx context.Context, p *sftpProtocol, name string, info fs.FileInfo, start int64, dst io.Writer, meter *transferMeter) (err error) {
	if err := verifyRemoteDirPath(p, path.Dir(name)); err != nil {
		return err
	}
	if err := verifyRemoteEntry(p, name, info); err != nil {
		return errors.Join(ErrRemoteTextChanged, err)
	}
	f, err := p.open(name, false)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	opened, err := f.Stat()
	if err != nil {
		return err
	}
	if !sameRemoteEntry(info, opened) {
		return ErrRemoteTextChanged
	}
	if err := f.readRange(ctx, dst, start, info.Size(), meter); err != nil {
		return err
	}
	if err := verifyRemoteDirPath(p, path.Dir(name)); err != nil {
		return err
	}
	if err := verifyRemoteEntry(p, name, info); err != nil {
		return errors.Join(ErrRemoteTextChanged, err)
	}
	return ctx.Err()
}

// A port at another host is not evidence about the selected local service.
func agentLocalPort(address string) (int64, bool) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return 0, false
	}
	ip, err := netip.ParseAddr(host)
	if host != "localhost" && (err != nil || !ip.IsLoopback()) {
		return 0, false
	}
	return agentPort(port)
}

// Ignore request targets and quoted headers. Only explicit status, service
// and upstream fields can contribute to the structured observations.
var agentAccessLog = regexp.MustCompile(`^\S+ \S+ \S+ \[([^\]]+)\] "[^"\r\n]*" ([1-5][0-9]{2}) (?:[0-9]+|-)(?: "[^"\r\n]*")* *(.*)$`)

func agentLogRecord(line string) (time.Time, int, string, string, bool) {
	text, rest, ok := strings.Cut(line, " ")
	if !ok {
		return time.Time{}, 0, "", "", false
	}
	at, err := time.Parse(time.RFC3339, text)
	var status, upstream, service string
	if err != nil {
		m := agentAccessLog.FindStringSubmatch(line)
		if m == nil {
			return time.Time{}, 0, "", "", false
		}
		at, err = time.Parse("02/Jan/2006:15:04:05 -0700", m[1])
		status, rest = m[2], m[3]
	}
	if err != nil || strings.ContainsAny(rest, "\"'") {
		return time.Time{}, 0, "", "", false
	}
	for _, field := range strings.Fields(rest) {
		key, value, found := strings.Cut(field, "=")
		if !found {
			continue
		}
		var dest *string
		switch key {
		case "status":
			dest = &status
		case "upstream", "upstream_addr":
			dest = &upstream
		case "service":
			dest = &service
		default:
			continue
		}
		if *dest != "" || value == "" {
			return time.Time{}, 0, "", "", false
		}
		*dest = value
	}
	code, err := strconv.Atoi(status)
	return at, code, upstream, service, err == nil && len(status) == 3 && code >= 100 && code < 600
}

func agentLogEvidence(data, service string, now time.Time) DiagnosticResult {
	start := now.Add(-agentLogMinutes * time.Minute)
	facts := map[string]int64{"http_502": 0, "instance_match": 0, "partial": 0}
	var previous time.Time
	var port int64
	var covered bool
	match := service != ""
	var detail strings.Builder
	fmt.Fprintf(&detail, "window=%s..%s", start.Format(time.RFC3339), now.Format(time.RFC3339))
	lineNumber := 0
	for line := range strings.SplitSeq(strings.TrimSuffix(data, "\n"), "\n") {
		lineNumber++
		at, status, address, instance, ok := agentLogRecord(line)
		if !ok || at.After(now) || at.Before(previous) {
			facts["partial"] = 1
			continue
		}
		previous = at
		if !at.After(start) {
			covered = true
		}
		if at.Before(start) || status != 502 {
			continue
		}
		facts["http_502"]++
		current, local := agentLocalPort(address)
		if facts["http_502"] == 1 {
			facts["first_502_unix"] = at.Unix()
			port = current
		}
		if !local || current != port {
			port = 0
		}
		if instance == "" || agentUnit(instance) != agentUnit(service) {
			match = false
		}
		if facts["http_502"] <= 8 {
			fmt.Fprintf(&detail, "\nline=%d %s status=502", lineNumber, at.UTC().Format(time.RFC3339))
			if local {
				fmt.Fprintf(&detail, " upstream_port=%d", current)
			}
		}
	}
	if !covered || previous.Before(start) {
		facts["partial"] = 1
	}
	if port > 0 {
		facts["upstream_port"] = port
		if match && facts["partial"] == 0 {
			facts["instance_match"] = 1
		}
	}
	fmt.Fprintf(&detail, "\nhttp_502=%d partial=%d instance_match=%d", facts["http_502"], facts["partial"], facts["instance_match"])
	return DiagnosticResult{Status: "success", Facts: facts, CommandResult: CommandResult{Output: detail.String()}}
}

// An explicit service label on a server directive disambiguates a pool of
// instances. A single upstream named for the service is also identifiable.
func agentConfigEvidence(data, service string) DiagnosticResult {
	facts := map[string]int64{"instance_match": 0, "partial": 0}
	var detail strings.Builder
	var upstream string
	var port int64
	var matches, candidates, lineNumber int
	for line := range strings.SplitSeq(data, "\n") {
		lineNumber++
		directive, comment, _ := strings.Cut(line, "#")
		fields := strings.Fields(directive)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "upstream":
			if upstream != "" || len(fields) != 3 || fields[2] != "{" {
				facts["partial"] = 1
				continue
			}
			upstream = fields[1]
		case "}":
			upstream = ""
		case "server":
			if upstream == "" {
				continue
			}
			if len(fields) < 2 || strings.Count(directive, ";") != 1 || !strings.HasSuffix(strings.TrimSpace(directive), ";") {
				facts["partial"] = 1
				continue
			}
			instance := upstream
			if label, ok := strings.CutPrefix(strings.TrimSpace(comment), "service="); ok {
				instance = label
			}
			current, local := agentLocalPort(strings.TrimSuffix(fields[1], ";"))
			identified := service != "" && agentUnit(instance) == agentUnit(service)
			if identified {
				matches++
				port = current
			}
			if local {
				candidates++
				if candidates <= 16 {
					fmt.Fprintf(&detail, "line=%d config_port=%d selected_service=%t\n", lineNumber, current, identified)
				}
			}
		case "include":
			if upstream != "" {
				facts["partial"] = 1
			}
		}
	}
	if upstream != "" || candidates == 0 {
		facts["partial"] = 1
	}
	if matches == 1 && port > 0 && facts["partial"] == 0 {
		facts["config_port"] = port
		facts["instance_match"] = 1
	}
	fmt.Fprintf(&detail, "local_upstreams=%d partial=%d instance_match=%d", candidates, facts["partial"], facts["instance_match"])
	return DiagnosticResult{Status: "success", Facts: facts, CommandResult: CommandResult{Output: detail.String()}}
}
