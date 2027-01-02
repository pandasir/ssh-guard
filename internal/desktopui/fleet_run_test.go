package desktopui

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
)

// The dialer only connects to the in-process SSH fixture for that exact host.
func fleetRunFixture(t *testing.T, count int, output func(int, string) string) (*App, []fleetTarget, int64) {
	t.Helper()
	a := newUnlockedTestApp(t)
	settings := enableTestAI(t, a, "http://127.0.0.1:11434/v1")
	writer := testCredentialWriter(t, a)
	secret, err := a.vault.EncryptSecret([]byte("fixture"))
	if err != nil {
		t.Fatal(err)
	}
	servers := make(map[string]*testSSHServer)
	var targets []fleetTarget
	for index := range count {
		server := newTestSSHServer(t, "fixture")
		server.execOutput = func(command string) string { return output(index, command) }
		host := store.Host{Name: fmt.Sprintf("worker-%d", index), Address: fmt.Sprintf("worker-%d.example", index), Port: 22, Username: "ops", AuthType: store.AuthPassword, EncSecretDEK: secret.EncDEK, EncSecretData: secret.EncSecret}
		servers[net.JoinHostPort(host.Address, "22")] = server
		id, err := writer.CreateHost(&host)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.store.UpsertKnownHost(&store.KnownHost{HostID: id, KeyType: server.pubKey.Type(), Fingerprint: ssh.FingerprintSHA256(server.pubKey), PublicKeyBase64: base64.StdEncoding.EncodeToString(server.pubKey.Marshal())}); err != nil {
			t.Fatal(err)
		}
		host.ID = id
		target, err := a.bindFleetTarget(fmt.Sprintf("H%d", index+1), host, nil)
		if err != nil {
			t.Fatal(err)
		}
		targets = append(targets, target)
	}
	a.dialConnFn = func(ctx context.Context, addr string) (net.Conn, error) {
		server := servers[addr]
		if server == nil {
			return nil, errors.New("unexpected target")
		}
		return server.dial(ctx, addr)
	}
	return a, targets, settings.Revision
}

func fleetRunPlan(targets []fleetTarget, checks ...string) ai.FleetPlan {
	var aliases []string
	for _, target := range targets {
		aliases = append(aliases, target.alias)
	}
	var plan ai.FleetPlan
	for _, check := range checks {
		plan.Steps = append(plan.Steps, ai.FleetStep{Hosts: aliases, Check: check, Purpose: "Check " + check})
	}
	return plan
}

func approvedFleetRun(t *testing.T, a *App, targets []fleetTarget, revision int64, plan ai.FleetPlan) *fleetRun {
	t.Helper()
	run, err := a.prepareFleetRun(t.Context(), "fixture", 1, targets, revision, plan, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if run.timeout != 30*time.Second || time.Until(run.expires) > time.Minute {
		t.Fatal("unexpected execution budget")
	}
	for _, item := range run.items {
		if item.authorized || item.confirmed || item.result.Status != "" {
			t.Fatalf("unexpected initial authorization: %v", item.result)
		}
		item.authorized = true
	}
	return run
}

func startFleetForTest(t *testing.T, a *App, ctx context.Context, run *fleetRun) <-chan ai.FleetResult {
	t.Helper()
	events, err := a.startFleetRun(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func collectFleetRun(t *testing.T, events <-chan ai.FleetResult) []ai.FleetResult {
	t.Helper()
	var results []ai.FleetResult
	deadline := time.After(6 * time.Second)
	for {
		select {
		case result, open := <-events:
			if !open {
				return results
			}
			if result.AuditError || result.TaskID != "fixture" || result.At.IsZero() {
				t.Fatalf("bad diagnostic result: %s %s", result.ID, result.Status)
			}
			results = append(results, result)
		case <-deadline:
			t.Fatal("scheduler did not finish")
		}
	}
}

func TestFleetRunOrderedOnceAndBounded(t *testing.T) {
	gate := make(chan struct{})
	defer func() {
		select {
		case <-gate:
		default:
			close(gate)
		}
	}()
	var calls, active, peak atomic.Int32
	var seen [6]atomic.Int32
	app, targets, revision := fleetRunFixture(t, 6, func(index int, cmd string) string {
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		calls.Add(1)
		switch count := seen[index].Add(1); count {
		case 1:
			if cmd != sshproxy.DiagnosticCommand("disk") {
				t.Error("wrong first command")
			}
			<-gate
		case 2:
			if cmd != sshproxy.DiagnosticCommand("kernel") {
				t.Error("wrong second command")
			}
		default:
			t.Error("host/check pair ran twice")
		}
		return "complete"
	})
	plan := fleetRunPlan(targets, "disk", "kernel")
	run := approvedFleetRun(t, app, targets, revision, plan)
	if calls.Load() != 0 {
		t.Fatal("preflight executed commands")
	}
	plan.Steps[1].Check = "inode"
	stream := startFleetForTest(t, app, t.Context(), run)
	if _, err := app.startFleetRun(t.Context(), run); !errors.Is(err, sshproxy.ErrDiagnosticInvalid) {
		t.Fatal("duplicate start accepted")
	}
	waitCond(t, 5*time.Second, func() bool { return active.Load() >= 4 }, "four concurrent checks")
	if calls.Load() != 4 || peak.Load() != 4 {
		t.Fatal("concurrency exceeded")
	}
	close(gate)
	got := collectFleetRun(t, stream)
	if len(got) != 12 || peak.Load() != 4 {
		t.Fatal("wrong result count or concurrency", len(got), peak.Load())
	}
	last := make(map[string]int)
	for _, result := range got {
		if result.Step != last[result.Host]+1 || result.Status != "success" || result.Attempt != 1 || result.Version != 1 {
			t.Fatal(result)
		}
		last[result.Host] = result.Step
	}
}

func TestFleetRunBudgetAcrossVersions(t *testing.T) {
	var calls atomic.Int32
	a, targets, revision := fleetRunFixture(t, 3, func(int, string) string { calls.Add(1); return strings.Repeat("x", fleetItemLimit+1024) })
	previous := []ai.FleetResult{{TaskID: "fixture", ID: "E1", Check: "disk", Host: "H1", Output: strings.Repeat("z", fleetItemLimit)}}
	remaining := fleetItemLimit + 17
	for bytesLeft := fleetOutputLimit - remaining; bytesLeft > 0; bytesLeft -= fleetItemLimit {
		previous = append(previous, ai.FleetResult{TaskID: "fixture", ID: fmt.Sprintf("E%d", len(previous)+1), Version: len(previous), Attempt: len(previous), Host: "H1", Check: "disk", Output: strings.Repeat("q", min(bytesLeft, fleetItemLimit))})
	}
	run, err := a.prepareFleetRun(t.Context(), "fixture", len(previous), targets, revision, fleetRunPlan(targets, "kernel"), previous, "")
	if err != nil || run.remaining != remaining {
		t.Fatal("incorrect budget", err)
	}
	for _, item := range run.items {
		item.authorized = true
	}
	got := collectFleetRun(t, startFleetForTest(t, a, t.Context(), run))
	total, skips := 0, 0
	for _, r := range got {
		if r.Status == "budget" {
			skips++
			continue
		}
		if r.Status != "success" || !r.Truncated || len(r.Output) > fleetItemLimit {
			t.Fatal("unchecked output", r.Status, len(r.Output))
		}
		total += len(r.Output)
	}
	if total != remaining || skips != 1 || calls.Load() != 2 {
		t.Fatal("output budget exceeded or new work after exhaustion", total, skips, calls.Load())
	}
}

func TestFleetRunPartialBudgetMatchesAudit(t *testing.T) {
	const remaining = 1024
	for _, tc := range []struct{ name, output, want string }{
		{"ascii", strings.Repeat("x", 2048), strings.Repeat("x", remaining)},
		{"split UTF-8 rune", strings.Repeat("中", 600), strings.Repeat("中", remaining/len("中"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, targets, revision := fleetRunFixture(t, 1, func(_ int, command string) string {
				if command != sshproxy.DiagnosticCommand("disk") {
					t.Error("started a check after exhausting the output budget")
				}
				return tc.output
			})
			run := approvedFleetRun(t, app, targets, revision, fleetRunPlan(targets, "disk", "kernel"))
			run.remaining = remaining
			results := collectFleetRun(t, startFleetForTest(t, app, t.Context(), run))
			if len(results) != 2 || results[1].Status != "budget" {
				t.Fatal("missing budget skip")
			}
			first := results[0]
			if first.Status != "success" || first.Output != tc.want || !first.Truncated {
				t.Fatalf("unexpected result: %s, %d bytes, truncated=%t", first.Status, len(first.Output), first.Truncated)
			}
			rows, err := app.store.ListAuditLogs(10)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range rows {
				if row.OperationID == run.items[0].operationID {
					if row.Result != first.Status || !strings.Contains(row.Detail, `"truncated":true`) {
						t.Fatalf("audit differs from retained output: %s %s", row.Result, row.Detail)
					}
					return
				}
			}
			t.Fatal("missing diagnostic audit")
		})
	}
}

func TestFleetRunConditionsAndExplicitRetry(t *testing.T) {
	var calls, inodes atomic.Int32
	gate := make(chan struct{})
	defer close(gate)
	a, targets, revision := fleetRunFixture(t, 3, func(index int, cmd string) string {
		calls.Add(1)
		if cmd == sshproxy.DiagnosticCommand("disk") {
			if index == 2 {
				return "unknown"
			}
			return fmt.Sprintf("Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/sda 100 50 50 %d%% /\n", []int{96, 62}[index])
		}
		if index != 0 || cmd != sshproxy.DiagnosticCommand("inode") {
			t.Error("ineligible follow-up")
		}
		if inodes.Add(1) == 1 {
			<-gate
			return "stale"
		}
		return "retried"
	})
	plan := fleetRunPlan(targets, "disk", "inode")
	plan.Steps[1].After, plan.Steps[1].Condition, plan.Steps[1].Threshold = 1, "root_gte", 90
	run := approvedFleetRun(t, a, targets, revision, plan)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events := startFleetForTest(t, a, ctx, run)
	waitCond(t, 4*time.Second, func() bool { return len(events) == 5 && inodes.Load() == 1 }, "eligible follow-up")
	cancel()
	prior := collectFleetRun(t, events)
	for _, r := range prior {
		if r.Step == 1 && r.Status != "success" || r.Step == 2 && r.Status != map[string]string{"H1": "unknown", "H2": "skipped", "H3": "missing"}[r.Host] || r.Output == "stale" {
			t.Fatal("bad conditional result", r)
		}
	}
	if calls.Load() != 4 || len(prior) != 6 {
		t.Fatal("wrong dispatch count")
	}
	if _, err := a.prepareFleetRun(t.Context(), "fixture", 2, targets, revision, plan, prior, "E1"); err == nil {
		t.Fatal("successful item accepted for retry")
	}
	retry, err := a.prepareFleetRun(t.Context(), "fixture", 2, targets, revision, plan, prior, "E4")
	if err != nil || len(retry.items) != 1 || retry.items[0].authorized || retry.items[0].confirmed || retry.items[0].prior.ID != "E1" {
		t.Fatal("retry lost its scope", err)
	}
	retry.items[0].authorized = true
	got := collectFleetRun(t, startFleetForTest(t, a, t.Context(), retry))
	if len(got) != 1 || got[0].ID != "E7" || got[0].Output != "retried" || got[0].Version != 2 || got[0].SourceVersion != 1 || got[0].Attempt != 2 || calls.Load() != 5 {
		t.Fatal("retry not isolated", got)
	}
}

func TestFleetRunStopAndTimeout(t *testing.T) {
	var calls atomic.Int32
	gate := make(chan struct{})
	defer close(gate)
	a, targets, revision := fleetRunFixture(t, 6, func(int, string) string { calls.Add(1); <-gate; return "late" })
	first := approvedFleetRun(t, a, targets[:1], revision, fleetRunPlan(targets[:1], "kernel"))
	first.timeout = 350 * time.Millisecond
	got := collectFleetRun(t, startFleetForTest(t, a, t.Context(), first))
	if len(got) != 1 || got[0].Status != "unknown" || got[0].Output != "" {
		t.Fatal("post-submit timeout was not unknown", got)
	}
	run := approvedFleetRun(t, a, targets, revision, fleetRunPlan(targets, "disk", "kernel"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream := startFleetForTest(t, a, ctx, run)
	waitCond(t, 4*time.Second, func() bool { return calls.Load() >= 5 }, "four active checks")
	cancel()
	// No active view is polling after a stop. Teardown must still complete.
	waitCond(t, 4*time.Second, func() bool { return len(stream) == 12 }, "all cancellation records")
	got = collectFleetRun(t, stream)
	for _, r := range got {
		if r.Status != "unknown" && r.Status != "cancelled" || r.Output != "" {
			t.Fatal("wrong cancelled result", r)
		}
	}
	if calls.Load() != 5 {
		t.Fatal("new checks started after stop")
	}
}
