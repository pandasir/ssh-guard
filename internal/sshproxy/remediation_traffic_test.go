package sshproxy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func TestRemediationTrafficAttribution(t *testing.T) {
	start := time.Date(2027, 1, 2, 11, 0, 0, 0, time.UTC)
	scope := TrafficScope{Path: "/logs/access.log", Service: "api-b", Port: 8102, Route: "/api/orders", MinRequests: 3, Window: time.Minute}
	if !scope.Valid() {
		t.Fatal("rejected business route")
	}
	for _, route := range []string{"", "relative", "/readyz", "/health", "/x/../orders", "/api/*", "/api/orders?probe=1", "/a\n"} {
		bad := scope
		bad.Route = route
		if bad.Valid() {
			t.Errorf("accepted route %q", route)
		}
	}
	result := TrafficResult{Started: start}
	line := "2027-01-02T11:00:12Z status=200 upstream=127.0.0.1:8102 service=api-b route=/api/orders"
	nginx := `127.0.0.1 - - [02/Jan/2027:11:00:13 +0000] "GET /api/orders?query=1 HTTP/1.1" 200 100 "-" "web client" upstream_addr=127.0.0.1:8102 service=api-b`
	excluded := []string{
		strings.Replace(line, "11:00:12", "10:59:59", 1),
		strings.Replace(line, "11:00:12", "11:01:00", 1),
		strings.Replace(line, "8102", "8001", 1),
		strings.Replace(line, "api-b", "api-a", 1),
		strings.Replace(line, "127.0.0.1", "192.0.2.4", 1),
		strings.Replace(line, "/api/orders", "/api/orders/other", 1),
		strings.Replace(line, "127.0.0.1:8102", "-", 1),
		strings.Replace(line, "127.0.0.1:8102", "127.0.0.1:8001, 127.0.0.1:8102", 1),
		line + " probe=true", line + " method=HEAD", line + " upstream=127.0.0.1:8102", line + " route=/other",
		strings.Replace(nginx, "GET", "HEAD", 1), strings.Replace(nginx, "/api/orders", "/health", 1),
	}
	result.observe([]byte(strings.Join(excluded, "\n")), scope, start.Add(2*time.Minute))
	if result.Excluded != len(excluded) || result.Requests != 0 || result.Failures != 0 {
		t.Fatalf("unattributable evidence counted: %+v", result)
	}
	result.observe([]byte(line+"\n"+nginx+"\n"+strings.Replace(line, "status=200", "status=502", 1)), scope, start.Add(time.Minute))
	if result.Requests != 3 || result.Failures != 1 || result.Excluded != len(excluded) {
		t.Fatal(result)
	}
}

func TestRemediationTrafficWindow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("SFTP fixture requires POSIX paths")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var reads atomic.Int32
	live, _ := connectSFTPTest(t, func(ch ssh.Channel) {
		reads.Add(1)
		srv, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(dir), sftp.ReadOnly())
		if err != nil {
			t.Error(err)
			return
		}
		_ = srv.Serve()
	}, false)
	scope := TrafficScope{Path: filepath.Join(dir, "access.log"), Route: "/api/orders", Service: "api-b", Port: 8102, MinRequests: 3, Window: 500 * time.Millisecond}
	const record = " status=200 route=/api/orders upstream=127.0.0.1:8102 service=api-b\n"
	valid := func() error { return nil }
	for _, tc := range []struct {
		name, status, reason         string
		requests, failures, excluded int
	}{
		{"success", "success", "", 3, 0, 0},
		{"502", "failed", "unexpected_status", 4, 1, 0},
		{"no traffic", "unverified", "no_traffic", 0, 0, 0},
		{"probe", "unverified", "excluded", 0, 0, 3},
		{"other", "unverified", "excluded", 0, 0, 3},
		{"few", "unverified", "insufficient", 2, 0, 0},
		{"rotation", "unverified", "rotated", 0, 0, 0},
		{"limit", "unverified", "truncated", 0, 0, 1},
		{"fragment", "unverified", "truncated", 3, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := "previous revision\n"
			if err := os.WriteFile(scope.Path, []byte(old), 0600); err != nil {
				t.Fatal(err)
			}
			check, err := live.StartTrafficCheck(t.Context(), scope, valid)
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now().UTC()
			line := start.Format(time.RFC3339Nano) + record
			newData := strings.Repeat(line, 3)
			switch tc.name {
			case "502":
				newData += strings.Replace(line, "status=200", "status=502", 1)
			case "no traffic":
				newData = ""
			case "probe":
				newData = strings.ReplaceAll(newData, "route=/api/orders", "route=/health")
			case "other":
				newData = strings.ReplaceAll(newData, "8102", "8001")
			case "few":
				newData = strings.Repeat(line, 2)
			case "rotation":
				old = "replaced revision\n"
			case "limit":
				newData = strings.Repeat("x", MaxDiagnosticOutputBytes+1)
			case "fragment":
				newData += strings.TrimSuffix(line, "\n")
			}
			if err := os.WriteFile(scope.Path, []byte(old+newData), 0600); err != nil {
				t.Fatal(err)
			}
			got, err := check.Verify(t.Context(), start, valid)
			if err != nil || got.Status != tc.status || got.Reason != tc.reason || got.Requests != tc.requests || got.Failures != tc.failures || got.Excluded != tc.excluded || got.Started != start || got.Ended.After(start.Add(scope.Window)) {
				t.Fatalf("verification: %+v %v", got, err)
			}
			before := reads.Load()
			if _, err := check.Verify(t.Context(), time.Now(), valid); !errors.Is(err, ErrDiagnosticInvalid) || before != reads.Load() {
				t.Fatal("baseline reused")
			}
		})
	}
	check, err := live.StartTrafficCheck(t.Context(), scope, valid)
	if err != nil {
		t.Fatal(err)
	}
	before := reads.Load()
	result, err := check.Verify(t.Context(), time.Now().Add(-scope.Window), valid)
	if err != nil || reads.Load() != before || result.Status != "unverified" {
		t.Fatalf("read after deadline: %+v %v", result, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := live.StartTrafficCheck(ctx, scope, valid); err == nil || reads.Load() != before {
		t.Fatal("read after cancellation")
	}
	if _, err := live.StartTrafficCheck(t.Context(), scope, func() error { return ErrDiagnosticInvalid }); err == nil || reads.Load() != before {
		t.Fatal("read after revocation")
	}
}
