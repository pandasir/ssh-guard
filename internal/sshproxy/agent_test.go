package sshproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
)

func TestAgentCheckBoundaries(t *testing.T) {
	for _, scope := range []AgentScope{
		{Service: "-p"}, {Service: "web;id"}, {Service: "api*"}, {Service: "web\n"}, {Service: "api/other"},
		{Container: "--all"}, {Container: "web development"}, {Container: "web'"}, {Container: "$(id)"},
		{Path: "/srv/../etc"}, {LogPath: "relative"}, {ConfigPath: "/"},
	} {
		if checks, err := AgentChecks(scope); err == nil || len(checks) != 0 {
			t.Fatalf("unscoped tool accepted: %+v", scope)
		}
	}
	scope := AgentScope{Service: "private-service", Container: "private-container", Path: "/private-data", LogPath: "/private-log", ConfigPath: "/private-config"}
	checks, err := AgentChecks(scope)
	if err != nil || len(checks) != 8 {
		t.Fatal(err, len(checks))
	}
	seen := make(map[string]bool)
	for _, c := range checks {
		if DiagnosticCommand(c.Name) != "" || seen[c.Name] || c.Description == "" || c.Operation == "" || strings.Contains(c.Description, "private-") {
			t.Fatalf("invalid or unscoped definition: %+v", c)
		}
		seen[c.Name] = true
		if AgentFactFields(c.Name) == "" || AgentFactAllowed(c.Name, "private-key", 1) {
			t.Fatal("missing whitelist", c.Name)
		}
		for _, f := range agentFacts[c.Name] {
			if !AgentFactAllowed(c.Name, f.name, f.max) || !AgentFactAllowed(c.Name, f.name, f.min) || AgentFactAllowed(c.Name, f.name, f.max+1) || AgentFactAllowed(c.Name, f.name, f.min-1) {
				t.Fatal("invalid fact bounds", c.Name, f)
			}
		}
	}
	cfg, server := diagnosticFixture(t)
	for _, name := range []string{"disk", "custom", "service api", "service", "log", "container"} {
		if _, err := PrepareAgentCheck(t.Context(), cfg.Store, cfg.Vault, *cfg.Host, AgentScope{}, name); !errors.Is(err, ErrDiagnosticUnavailable) {
			t.Fatalf("unexpected access for %q: %v", name, err)
		}
	}
	for _, c := range checks {
		p := mustAgentPlan(t, cfg, scope, c.Name)
		if p.Run(t.Context(), cfg, nil, true).Err == nil {
			t.Fatalf("agent check usable in script path: %s", c.Name)
		}
	}
	if len(server.exec) != 0 {
		t.Fatal("catalog accessed remote host")
	}
}

func mustAgentPlan(t *testing.T, cfg BridgeConfig, scope AgentScope, name string) *ScriptPlan {
	t.Helper()
	plan, err := PrepareAgentCheck(t.Context(), cfg.Store, cfg.Vault, *cfg.Host, scope, name)
	if err != nil {
		t.Fatalf("preflight %s: %v", name, err)
	}
	return plan
}

const serviceOutput = `Id=api-b.service
LoadState=loaded
ActiveState=active
MainPID=1234
NRestarts=1
ActiveEnterTimestamp=Fri 2026-11-20 08:30:00 UTC
ListenPort=8102
`

func writeAgentResult(ch ssh.Channel, output string, status uint32) {
	_, _ = io.WriteString(ch, output)
	_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{status}))
}

func TestAgentDiagnosticBindsSessionAndApproval(t *testing.T) {
	cfg, server := diagnosticFixture(t)
	server.run = func(ch ssh.Channel) { writeAgentResult(ch, serviceOutput, 0) }
	for _, rule := range []store.GuardRule{
		{Name: "review", Pattern: "systemctl show", Action: "confirm"},
		{Name: "block", Pattern: "docker --host", Action: "block"},
	} {
		if err := cfg.Store.SaveGuardRule(t.Context(), cfg.Vault, rule); err != nil {
			t.Fatal(err)
		}
	}
	scope := AgentScope{Service: "api-b", Container: "web"}
	if _, err := PrepareAgentCheck(t.Context(), cfg.Store, cfg.Vault, *cfg.Host, scope, "container"); !errors.Is(err, ErrSnippetBlocked) {
		t.Fatalf("guard did not block: %v", err)
	}
	live, err := DialSession(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	for _, tc := range []struct{ id, status string }{
		{"offline", "invalid"}, {"wrong-session", "invalid"}, {"denied", "blocked"}, {"expired", "expired"}, {"audit-error", "failed"}, {"revoked", "invalid"},
	} {
		p := mustAgentPlan(t, cfg, scope, "service")
		approval := diagnosticApproval(tc.id)
		approval.SessionID = live.SessionID()
		approval.Confirmed = true
		target := live
		switch tc.id {
		case "offline":
			target = nil
		case "wrong-session":
			approval.SessionID = "other"
		case "denied":
			approval.Confirmed = false
		case "expired":
			approval.Expires = time.Now().Add(-time.Second)
		case "audit-error":
			if err := cfg.Store.RecordDiagnosticSkip(t.Context(), *cfg.Host, "other", tc.id, "service", 1, 1, 1, "skipped"); err != nil {
				t.Fatal(err)
			}
		case "revoked":
			var calls atomic.Int32
			approval.Validate = func(context.Context) error {
				if calls.Add(1) > 1 {
					return ErrDiagnosticInvalid
				}
				return nil
			}
		}
		got := p.RunDiagnostic(t.Context(), cfg, target, approval)
		if got.Status != tc.status || got.AuditError != (tc.id == "audit-error") || len(server.exec) != 0 {
			t.Fatalf("%s: %+v, commands=%d", tc.id, got, len(server.exec))
		}
	}
	plan := mustAgentPlan(t, cfg, scope, "service")
	if plan.Confirmation() != "review" {
		t.Fatal(plan.Confirmation())
	}
	approval := diagnosticApproval("once")
	approval.SessionID, approval.Confirmed = live.SessionID(), true
	results := make(chan DiagnosticResult, 2)
	for range 2 {
		go func() { results <- plan.RunDiagnostic(t.Context(), cfg, live, approval) }()
	}
	first, second := <-results, <-results
	if first.Status == "invalid" {
		first, second = second, first
	}
	if first.Status != "success" || first.Facts["listen_port"] != 8102 || first.Facts["instance_match"] != 1 || first.AuditError || second.Status != "invalid" || len(server.exec) != 1 || <-server.exec != plan.command {
		t.Fatalf("single-use operation: %+v / %+v", first, second)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case data := <-server.input:
		if len(data) != 0 {
			t.Fatalf("diagnostic sent %d bytes to shell", len(data))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shell never closed")
	}
	rows, err := cfg.Store.ListAuditLogs(100)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.EventType == "AI_DIAGNOSTIC" && (strings.Contains(r.Detail, "systemctl") || strings.Contains(r.Detail, "api-b") || strings.Contains(r.Detail, "8102")) {
			t.Fatalf("command or result leaked into audit: %+v", r)
		}
	}
}

func TestAgentInstanceEvidence(t *testing.T) {
	scope := AgentScope{Service: "api-b", Container: "api-container"}
	docker := "Id=" + strings.Repeat("a", 64) + "\nName=/api-container\nState=running\nStarted=2026-11-20T08:30:00.001Z\nRestarts=4\nMapping=8102/tcp:8002\nCPU=30.1%\nMemory=2.5MiB / 1GiB\nMemoryLimit=1073741824\nRestartPolicy=unless-stopped\n"
	started := time.Date(2026, 11, 20, 8, 30, 0, 0, time.UTC).Unix()
	for _, tc := range []struct {
		tool, data string
		want       map[string]int64
	}{
		{"service", serviceOutput, map[string]int64{"instance_match": 1, "service_active": 1, "listen_port": 8102, "restarts": 1, "started_unix": started}},
		{"service", serviceOutput + "ListenPort=8888\n", map[string]int64{"service_active": 1, "restarts": 1, "started_unix": started}},
		{"service", strings.Replace(serviceOutput, "api-b", "api-a", 1), nil},
		{"service", serviceOutput + "MainPID=77\n", nil},
		{"service", "No permission", nil},
		{"container", docker + "Env=private-value\n", map[string]int64{
			"container_running": 1, "container_port": 8102, "published_port": 8002, "cpu_tenths": 301, "memory_bytes": 2621440,
			"memory_limit_bytes": 1073741824, "auto_restart": 1, "restarts": 4, "started_unix": started,
		}},
		{"container", strings.Replace(docker, "api-container", "other-container", 1), nil},
		{"container", "private-value", nil},
	} {
		got := agentInstanceResult(scope, tc.tool, tc.data)
		if !maps.Equal(got.Facts, tc.want) || strings.Contains(got.Output, "private-value") || (tc.want == nil) != (got.Status == "unavailable") {
			t.Errorf("%s got %+v, want %v", tc.tool, got, tc.want)
		}
	}
}

func TestAgentCheckServiceUnavailable(t *testing.T) {
	cfg, server := diagnosticFixture(t)
	server.run = func(ch ssh.Channel) { writeAgentResult(ch, "access denied: private-value", 127) }
	live, err := DialSession(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	for _, name := range []string{"container", "service"} {
		plan := mustAgentPlan(t, cfg, AgentScope{Service: "api-b", Container: "api-container"}, name)
		approval := diagnosticApproval(name)
		approval.SessionID = live.SessionID()
		got := plan.RunDiagnostic(t.Context(), cfg, live, approval)
		if got.Status != "unavailable" || len(got.Facts) > 0 || got.Output != "" || got.AuditError {
			t.Fatalf("%s: %+v", name, got)
		}
	}
}

func agentSampleFixture(n int) string {
	return fmt.Sprintf(`cpu %d 0 0 %d 0 0 0 0
MemTotal: 8000 kB
MemAvailable: 3000 kB
SwapTotal: 500 kB
SwapFree: 400 kB
uptime %d 0
@network
eth0: %d 0 0 0 0 0 0 0 %d 0 0 0 0 0 0 0
@mounts
/dev/sda 2000 900 1100 45%% /srv/data
@processes
22 10.4 512 nginx
`, n*90, n*10, n*100, n*1000, n*200)
}

func TestAgentSampleRatesAndRanking(t *testing.T) {
	var previous ServerStats
	var samples []ServerStats
	for i, n := range []int{1, 2, 3, 1} {
		s, err := parseServerStats(agentSampleFixture(n), previous, time.Unix(int64(i+1), 0))
		if err != nil {
			t.Fatal(err)
		}
		previous = s
		if n == 1 {
			samples = nil
		}
		samples = append(samples, s)
		f := agentSampleResult("resources", samples).Facts
		if n == 1 {
			for _, key := range []string{"cpu_percent", "previous_cpu_percent", "rx_bytes_sec", "tx_bytes_sec"} {
				if _, exists := f[key]; exists {
					t.Fatalf("no rate for baseline/reboot: %s=%d", key, f[key])
				}
			}
		}
		if n == 2 {
			processes := agentSampleResult("processes", samples)
			if !strings.Contains(processes.Output, "nginx") || processes.Facts["top_repeated"] != 1 || processes.Facts["top_cpu_tenths"] != 104 {
				t.Fatal(processes)
			}
		}
		if n == 3 && (f["previous_cpu_percent"] != 90 || f["cpu_percent"] != 90 || f["rx_bytes_sec"] != 1000 || f["memory_percent"] != 62 || f["disk_percent"] != 45 || f["swap_percent"] != 20) {
			t.Fatal(f)
		}
	}
}

func TestAgentSampleMissingValues(t *testing.T) {
	data := strings.Replace(agentSampleFixture(1), "MemAvailable: 3000", "MemAvailable: 0", 1)
	data = strings.Replace(data, "eth0:", "lo:", 1)
	data = strings.Replace(data, "10.4 512", "invalid 512", 1)
	first, err := parseServerStats(data, ServerStats{}, time.Unix(10, 0))
	if err != nil {
		t.Fatal(err)
	}
	second, err := parseServerStats(data, first, time.Unix(11, 0))
	if err != nil || len(second.Processes) > 0 || second.MemoryUsed != second.MemoryTotal || second.ReceivedPerSecond != -1 {
		t.Fatalf("invented missing metric: %+v, %v", second, err)
	}
	if _, err := parseServerStats(strings.Replace(data, "cpu 90", "cpu unknown", 1), first, time.Unix(12, 0)); err == nil {
		t.Fatal("invalid CPU counter was accepted as zero")
	}
}

func TestAgentSampleCancelledInFlight(t *testing.T) {
	cfg, server := diagnosticFixture(t)
	var polls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	server.run = func(ch ssh.Channel) {
		if polls.Add(1) == 1 {
			close(started)
			<-release
			return
		}
		writeAgentResult(ch, agentSampleFixture(1), 0)
	}
	live, err := DialSession(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	plan := mustAgentPlan(t, cfg, AgentScope{}, "resources")
	approval := diagnosticApproval("cancel-samples")
	approval.SessionID = live.SessionID()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan DiagnosticResult, 1)
	go func() { done <- plan.RunDiagnostic(ctx, cfg, live, approval) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("no first sample")
	}
	cancel()
	select {
	case got := <-done:
		if got.Status != "unknown" || got.AuditError || got.Output != "" || len(got.Facts) != 0 || len(server.exec) != 1 {
			t.Fatalf("stopped sample: %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled check waited for remote completion")
	}
	if _, err := live.SampleServer(t.Context(), ServerStats{}); err != nil || polls.Load() != 2 || !live.TransportOpen() {
		t.Fatalf("stopped task affected foreground monitor: %v, polls=%d", err, polls.Load())
	}
}
