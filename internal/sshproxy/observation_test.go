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

	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
)

func observationApproval(live *LiveSession, n int) ObservationApproval {
	a := ObservationApproval{TaskID: "watch", OperationID: fmt.Sprintf("point-%d", n), Sample: n, Version: 1, MaxOutputBytes: MaxDiagnosticOutputBytes,
		Expires: time.Now().Add(10 * time.Second), Validate: func(ctx context.Context) error { return ctx.Err() }}
	if live != nil {
		a.SessionID = live.SessionID()
	}
	return a
}

func observationPlan(t *testing.T, cfg BridgeConfig, scope ObservationScope, name string) *ScriptPlan {
	t.Helper()
	p, err := PrepareObservation(t.Context(), cfg.Store, cfg.Vault, *cfg.Host, scope, name)
	if err != nil {
		t.Fatalf("prepare %s: %v", name, err)
	}
	return p
}

func TestObservationChecksAndApproval(t *testing.T) {
	scope := ObservationScope{Service: "api-b", LogPath: "/private/log", Route: "/orders", ConfigPath: "/private/config", Port: 8102}
	checks, err := ObservationChecks(scope)
	if err != nil || len(checks) != 4 {
		t.Fatalf("catalog %+v, %v", checks, err)
	}
	for _, c := range checks {
		if c.Operation == "" || strings.Contains(c.Description, "/private/") || DiagnosticCommand(c.Name) != "" {
			t.Fatal("unreviewed check", c.Name)
		}
	}
	for _, bad := range []ObservationScope{{Service: "nginx; echo"}, {Service: "api", LogPath: "/a", Route: "/path/../other"}, {Service: "api", LogPath: "/a", Route: "/health"}, {Service: "api", LogPath: "/a", Route: "/orders", Port: 65536}, {ConfigPath: "/cfg"}, {Service: "app", ConfigPath: "/../cfg"}} {
		if _, err := ObservationChecks(bad); err == nil {
			t.Fatalf("bad scope admitted %+v", bad)
		}
	}
	cfg, server := diagnosticFixture(t)
	server.run = func(ch ssh.Channel) {
		writeAgentResult(ch, serviceOutput+"Version=1.2.3-rc1\nIgnored=private-value\n", 0)
	}
	for _, rule := range []store.GuardRule{{Name: "approve", Pattern: "systemctl show", Action: "confirm"}, {Name: "deny", Pattern: "/proc/meminfo", Action: "block"}} {
		if err := cfg.Store.SaveGuardRule(t.Context(), cfg.Vault, rule); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := PrepareObservation(t.Context(), cfg.Store, cfg.Vault, *cfg.Host, scope, "resources"); !errors.Is(err, ErrSnippetBlocked) {
		t.Fatalf("hard block: %v", err)
	}
	if _, err := PrepareObservation(t.Context(), cfg.Store, cfg.Vault, *cfg.Host, scope, "processes"); !errors.Is(err, ErrDiagnosticUnavailable) {
		t.Fatalf("agent tools broadened observation: %v", err)
	}
	live, err := DialSession(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	for i, test := range []struct {
		status string
		alter  func(*ObservationApproval)
	}{
		{"blocked", func(a *ObservationApproval) { a.Confirmed = false }},
		{"expired", func(a *ObservationApproval) { a.Expires = time.Now().Add(-time.Second) }},
		{"invalid", func(a *ObservationApproval) { a.SessionID = "other" }},
		{"invalid", func(a *ObservationApproval) { a.Validate = func(context.Context) error { return ErrDiagnosticInvalid } }},
		{"budget", func(a *ObservationApproval) { a.MaxOutputBytes-- }},
		{"failed", func(a *ObservationApproval) { a.OperationID = "point-1" }},
	} {
		p := observationPlan(t, cfg, scope, "service")
		if p.Confirmation() != "approve" || p.Run(t.Context(), cfg, live, true).Err == nil || p.RunDiagnostic(t.Context(), cfg, live, diagnosticApproval("bypass")).Status != "invalid" {
			t.Fatal("wrong approval path")
		}
		a := observationApproval(live, i+1)
		a.Confirmed = true
		test.alter(&a)
		r := p.RunObservation(t.Context(), cfg, live, a)
		if r.Status != test.status || r.AuditError != (test.status == "failed") || len(server.exec) != 0 || len(r.Facts) > 0 {
			t.Fatalf("case %d: %+v", i, r)
		}
	}
	p := observationPlan(t, cfg, scope, "service")
	a := observationApproval(live, 7)
	a.Confirmed = true
	r := p.RunObservation(t.Context(), cfg, live, a)
	if r.Status != "success" || r.AuditError || len(server.exec) != 1 || <-server.exec != checks[1].Operation || r.Facts["service_active"] != 1 || r.Facts["listen_port"] != 8102 || r.ServiceVersion != "1.2.3-rc1" || strings.Contains(fmt.Sprint(r), "private-value") {
		t.Fatalf("service result %+v", r)
	}
	a.OperationID = "repeat"
	if again := p.RunObservation(t.Context(), cfg, live, a); again.Status != "invalid" {
		t.Fatal("reused observation approval")
	}
	if again := observationPlan(t, cfg, scope, "service").RunObservation(t.Context(), cfg, live, a); !again.AuditError || len(server.exec) > 0 {
		t.Fatal("replayed scheduled point")
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case data := <-server.input:
		if len(data) > 0 {
			t.Fatal("observation wrote PTY input")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shell still open")
	}
	logs, err := cfg.Store.ListAuditLogs(60)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range logs {
		if strings.Contains(entry.Detail, "private-value") || strings.Contains(entry.Detail, "systemctl") || strings.Contains(entry.Detail, "1.2.3-rc1") {
			t.Fatal("external data in audit")
		}
	}
}

func TestObservationIndependentTransportCountersAndLimits(t *testing.T) {
	cfg, server := diagnosticFixture(t)
	var count atomic.Int32
	server.run = func(ch ssh.Channel) {
		switch count.Add(1) {
		case 1, 3:
			writeAgentResult(ch, agentSampleFixture(1), 0)
		case 2:
			writeAgentResult(ch, agentSampleFixture(2), 0)
		default:
			writeAgentResult(ch, strings.Repeat("x", MaxDiagnosticOutputBytes+1), 0)
		}
	}
	var prior *ObservationCursor
	for i := 1; i <= 4; i++ {
		a := observationApproval(nil, i)
		a.Previous = prior
		p := observationPlan(t, cfg, ObservationScope{}, "resources")
		r := p.RunObservation(t.Context(), cfg, nil, a)
		if i == 4 {
			if !r.Truncated || r.Bytes != MaxDiagnosticOutputBytes || len(r.Facts) != 0 || r.Next != nil {
				t.Fatalf("oversized sample %+v", r)
			}
			break
		}
		if r.Status != "success" || r.Next == nil || r.Facts["memory_percent"] != 62 || r.Bytes == 0 || r.AuditError || strings.Contains(fmt.Sprint(r.Next), "nginx") {
			t.Fatalf("point %d: %+v", i, r)
		}
		cpu, ok := r.Facts["cpu_percent"]
		if i == 2 && (!ok || cpu != 90) || i != 2 && ok || i == 1 && r.Reason != "no_baseline" || i == 3 && r.Reason != "reset" {
			t.Fatalf("bad CPU continuity %+v", r)
		}
		prior = r.Next
	}
	if count.Load() != 4 {
		t.Fatalf("duplicate checks %d", count.Load())
	}
}

func TestObservationMonitorSharesReadAndCancellation(t *testing.T) {
	cfg, server := diagnosticFixture(t)
	ready, release := make(chan struct{}), make(chan struct{})
	server.run = func(ch ssh.Channel) {
		select {
		case <-ready:
			writeAgentResult(ch, agentSampleFixture(2), 0)
		default:
			close(ready)
			<-release
			writeAgentResult(ch, agentSampleFixture(1), 0)
		}
	}
	live, err := DialSession(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	goResult := make(chan error, 1)
	go func() { _, err := live.SampleServer(t.Context(), ServerStats{}); goResult <- err }()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("monitor not started")
	}
	a := observationApproval(live, 1)
	p := observationPlan(t, cfg, ObservationScope{}, "resources")
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	result := p.RunObservation(ctx, cfg, live, a)
	close(release)
	if err := <-goResult; err != nil {
		t.Fatal("stopped an independent foreground monitor", err)
	}
	if result.Status != "timeout" || len(server.exec) != 1 || result.AuditError {
		t.Fatalf("bad timeout: %+v exec=%d", result, len(server.exec))
	}
	if !live.TransportOpen() {
		t.Fatal("observation cancelled the original transport")
	}
}

func TestObservationHTTPAndConfigWindow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX SFTP fixture")
	}
	dir := canonicalTempDir(t)
	live, recordings := connectSFTPTest(t, sftpFixtureHandler(dir), false)
	cfg := BridgeConfig{Store: live.store, Vault: recordings.vault, Host: live.host}
	start := time.Now().UTC().Truncate(time.Second).Add(-90 * time.Second)
	scope := ObservationScope{Service: "api-b", LogPath: filepath.Join(dir, "access.log"), ConfigPath: filepath.Join(dir, "nginx.conf"), Route: "/orders", Port: 8002}
	if err := os.WriteFile(scope.ConfigPath, []byte(agentConfigExample), 0600); err != nil {
		t.Fatal(err)
	}
	configApproval := observationApproval(live, 1)
	configApproval.OperationID = "config-1"
	config := observationPlan(t, cfg, scope, "config").RunObservation(t.Context(), cfg, live, configApproval)
	if config.Status != "success" || config.Facts["config_port"] != 8002 || config.Bytes != len(agentConfigExample)*2 || len(config.Facts) != 1 {
		t.Fatalf("wrong config result %+v", config)
	}
	line := func(offset, code int) string {
		return fmt.Sprintf("%s status=%d route=/orders upstream=127.0.0.1:8002 service=api-b message=private-data\n", start.Add(time.Duration(offset)*time.Second).Format(time.RFC3339), code)
	}
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(scope.LogPath, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	observe := func(n int, prior *ObservationCursor) ObservationSample {
		t.Helper()
		a := observationApproval(live, n)
		a.Previous = prior
		a.From = start.Add(time.Duration(n-1) * 10 * time.Second)
		a.Until = a.From.Add(10 * time.Second)
		return observationPlan(t, cfg, scope, "http").RunObservation(t.Context(), cfg, live, a)
	}
	log := line(-1, 500) + line(0, 200) + line(1, 502) + line(2, 503) + strings.Replace(line(3, 502), "api-b", "other", 1) + strings.Replace(line(4, 502), "/orders", "/other", 1) + strings.Replace(line(5, 502), "8002", "8001", 1) + line(10, 502)
	write(log)
	first := observe(1, nil)
	if first.Status != "success" || first.Facts["requests"] != 3 || first.Facts["http_5xx"] != 2 || first.Facts["http_502"] != 1 || first.SourceID == "" || !first.FirstError.Equal(start.Add(time.Second)) || strings.Contains(fmt.Sprint(first), "private-data") {
		t.Fatalf("wrong interval %+v", first)
	}
	write(log + line(11, 200))
	second := observe(2, first.Next)
	if second.Status != "success" || second.Facts["requests"] != 2 || second.Facts["http_502"] != 1 || second.Offset != first.EndOffset || second.SourceID != first.SourceID || second.Bytes >= first.Bytes {
		t.Fatalf("duplicate or lost boundary %+v", second)
	}
	quiet := observe(3, second.Next)
	if quiet.Status != "success" || quiet.Facts["requests"] != 0 || quiet.EndOffset != quiet.Offset {
		t.Fatalf("wrong zero traffic %+v", quiet)
	}
	write(line(31, 200))
	if r := observe(4, quiet.Next); r.Reason != "rotated" || len(r.Facts) != 0 {
		t.Fatalf("rotation: %+v", r)
	}
	write(strings.Repeat(line(41, 200), 1000))
	if r := observe(5, nil); !r.Truncated || len(r.Facts) != 0 || r.Bytes > MaxDiagnosticOutputBytes {
		t.Fatalf("truncation: %+v", r)
	}
	write(line(55, 502) + line(51, 200))
	if r := observe(6, nil); r.Reason != "clock_skew" || r.Facts != nil {
		t.Fatalf("time skew: %+v", r)
	}
	write(line(63, 200) + "unfinished")
	if r := observe(7, nil); r.Reason != "incomplete" || r.Facts != nil {
		t.Fatalf("partial line: %+v", r)
	}
	write(strings.Replace(line(71, 503), " upstream=127.0.0.1:8002", "", 1))
	scope.Port = 0
	if r := observe(8, nil); r.Status != "success" || r.Facts["http_5xx"] != 1 {
		t.Fatalf("optional port: %+v", r)
	}
	entries, err := live.store.ListAuditLogs(40)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Detail, "private-data") || strings.Contains(entry.Detail, "127.0.0.1:8002") || strings.Contains(entry.Detail, "unrelated config") {
			t.Fatal("raw file contents in audit")
		}
	}
}

func TestObservationPolicyRecheckedBeforeExec(t *testing.T) {
	cfg, server := diagnosticFixture(t)
	server.run = func(ch ssh.Channel) { _, _ = io.WriteString(ch, "private-data") }
	live, err := DialSession(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	var calls atomic.Int32
	a := observationApproval(live, 1)
	a.Validate = func(ctx context.Context) error {
		if calls.Add(1) >= 3 {
			return ErrDiagnosticInvalid
		}
		return ctx.Err()
	}
	r := observationPlan(t, cfg, ObservationScope{}, "resources").RunObservation(t.Context(), cfg, live, a)
	if r.Status != "invalid" || r.AuditError || len(server.exec) > 0 {
		t.Fatalf("dispatched invalidated sample: %+v", r)
	}
}
