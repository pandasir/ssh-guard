package desktopui

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

func (a *App) bindFleetTarget(alias string, host store.Host, live *sshproxy.LiveSession) (fleetTarget, error) {
	inv, err := a.store.ReadRouteInventory(context.Background(), []int64{host.ID})
	if err != nil {
		return fleetTarget{}, err
	}
	return a.bindFleetSource(inv, alias, host, live)
}

func (a *App) fleetSourcesCurrent(ctx context.Context, targets []fleetTarget) bool {
	sources := newFleetSources(targets, 0)
	inv, err := a.store.ReadRouteInventory(ctx, sources.ids)
	return err == nil && a.currentFleetRoutes(targets, inv)
}

func TestFleetRunRechecksEveryHop(t *testing.T) {
	var calls atomic.Int32
	a, targets, rev := fleetRunFixture(t, 2, func(int, string) string { calls.Add(1); return "unexpected" })
	writer := testCredentialWriter(t, a)
	hop, target := targets[0].host, targets[1].host
	if err := a.store.SaveHostLabel(store.GroupLabel, 0, "production"); err != nil {
		t.Fatal(err)
	}
	groups, err := a.store.ListHostLabels(store.GroupLabel)
	if err != nil || len(groups) != 1 {
		t.Fatal("missing group", err)
	}
	target.JumpIDs = []int64{hop.ID}
	if err := writer.UpdateHost(&target); err != nil {
		t.Fatal(err)
	}
	frozen, err := a.bindFleetTarget("H1", target, nil)
	if err != nil {
		t.Fatal(err)
	}
	selected := []fleetTarget{frozen}
	for _, change := range []struct {
		name string
		host store.Host
		edit func(*store.Host)
	}{
		{"jump address", hop, func(h *store.Host) { h.Address = "other.example" }},
		{"jump account", hop, func(h *store.Host) { h.Username = "other" }},
		{"jump credential", hop, func(h *store.Host) { h.EncSecretData = "changed" }},
		{"jump group", hop, func(h *store.Host) { h.GroupID = groups[0].ID }},
		{"target group", target, func(h *store.Host) { h.GroupID = groups[0].ID }},
		{"target endpoint", target, func(h *store.Host) { h.Port++ }},
	} {
		t.Run(change.name, func(t *testing.T) {
			run := approvedFleetRun(t, a, selected, rev, fleetRunPlan(selected, "disk"))
			pin, err := a.store.GetKnownHost(change.host.ID)
			if err != nil {
				t.Fatal(err)
			}
			updated := change.host
			change.edit(&updated)
			if err := writer.UpdateHost(&updated); err != nil {
				t.Fatal(err)
			}
			if a.fleetSourcesCurrent(t.Context(), selected) {
				t.Fatal("changed source still active")
			}
			results := collectFleetRun(t, startFleetForTest(t, a, t.Context(), run))
			if len(results) != 1 || results[0].Status != "invalid" || calls.Load() != 0 {
				t.Fatal("changed target executed", results)
			}
			if err := writer.UpdateHost(&change.host); err != nil {
				t.Fatal(err)
			}
			// Editing an endpoint clears its saved trust, even on changing it back.
			if err := a.store.UpsertKnownHost(pin); err != nil {
				t.Fatal(err)
			}
		})
	}
	settings, err := a.store.AISettings(t.Context(), a.vault)
	if err != nil {
		t.Fatal(err)
	}
	settings.BaseURL = "https://example.org/v1"
	settings.Hosts[hop.ID] = ai.LocalOnly
	if err := a.store.SaveAISettings(t.Context(), a.vault, settings, nil, false); err != nil {
		t.Fatal(err)
	}
	if !a.fleetSourcesCurrent(t.Context(), selected) || a.verifyFleetSources(t.Context(), newFleetSources(selected, settings.Revision+1)) == nil {
		t.Fatal("jump policy did not constrain model use independently of local comparison")
	}
}

func TestFleetRunRejectsReplacedSharedIdentity(t *testing.T) {
	a, targets, _ := fleetRunFixture(t, 1, func(int, string) string { return "" })
	writer := testCredentialWriter(t, a)
	secret, err := a.vault.EncryptSecret([]byte("first-key"))
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.SaveSSHKey(store.SSHKey{Name: "shared", Secret: *secret}); err != nil {
		t.Fatal(err)
	}
	keys, err := a.store.ListSSHKeys()
	if err != nil || len(keys) != 1 {
		t.Fatal("missing shared identity", err)
	}
	host := targets[0].host
	host.AuthType, host.SSHKeyID = store.AuthPrivateKey, keys[0].ID
	host.EncSecretDEK, host.EncSecretData = "", ""
	if err := writer.UpdateHost(&host); err != nil {
		t.Fatal(err)
	}
	target, err := a.bindFleetTarget("H1", host, nil)
	if err != nil || !a.fleetSourcesCurrent(t.Context(), []fleetTarget{target}) {
		t.Fatal("could not bind key", err)
	}
	replacement, err := a.vault.EncryptSecret([]byte("replacement-key"))
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.SaveSSHKey(store.SSHKey{ID: keys[0].ID, Name: "shared", Secret: *replacement}); err != nil {
		t.Fatal(err)
	}
	if a.fleetSourcesCurrent(t.Context(), []fleetTarget{target}) {
		t.Fatal("reused approval under a replaced key")
	}
}

func TestFleetRunCannotRebindAfterReconnect(t *testing.T) {
	var calls atomic.Int32
	server := newTestSSHServer(t, "fixture")
	server.execOutput = func(string) string { calls.Add(1); return "6.1.0" }
	a, p := connectedFixture(t, server)
	settings := enableTestAI(t, a, "http://127.0.0.1:11434/v1")
	live := p.conn.liveSession()
	target, err := a.bindFleetTarget("H1", p.host, live)
	if err != nil {
		t.Fatal(err)
	}
	targets := []fleetTarget{target}
	plan := fleetRunPlan(targets, "kernel")
	first := approvedFleetRun(t, a, targets, settings.Revision, plan)
	if got := collectFleetRun(t, startFleetForTest(t, a, t.Context(), first)); len(got) != 1 || got[0].Status != "success" {
		t.Fatal("could not reuse original session", got)
	}
	run := approvedFleetRun(t, a, targets, settings.Revision, plan)
	a.runUI(func() { a.reconnectTab(p) })
	waitForDrawer(t, a, "replacement SSH session", func() bool { return p.status == "connected" && p.conn.liveSession() != live })
	if a.fleetSourcesCurrent(t.Context(), targets) {
		t.Fatal("stale connection retained")
	}
	if _, err := a.startFleetRun(t.Context(), run); !errors.Is(err, sshproxy.ErrDiagnosticInvalid) || calls.Load() != 1 {
		t.Fatal("replacement connection took prior approval", err)
	}
}

func TestFleetRunIndependentApprovalAndExpiration(t *testing.T) {
	var calls atomic.Int32
	a, targets, revision := fleetRunFixture(t, 2, func(int, string) string { calls.Add(1); return "6.1.0" })
	if err := a.store.SaveGuardRule(t.Context(), a.vault, store.GuardRule{Name: "review this item", Action: "confirm", Pattern: "uname"}); err != nil {
		t.Fatal(err)
	}
	plan := fleetRunPlan(targets, "kernel")
	run := approvedFleetRun(t, a, targets, revision, plan)
	if run.items[0].confirmation == "" {
		t.Fatal("lost guard confirmation")
	}
	run.items[0].confirmed = true
	results := collectFleetRun(t, startFleetForTest(t, a, t.Context(), run))
	if len(results) != 2 || calls.Load() != 1 {
		t.Fatal("approval carried across targets")
	}
	for _, result := range results {
		if result.Host == "H1" && result.Status != "success" || result.Host == "H2" && result.Status != "unauthorized" {
			t.Fatal(result)
		}
	}
	expired := approvedFleetRun(t, a, targets, revision, plan)
	expired.items[0].authorized = false
	expired.items[1].confirmed = true
	expired.expires = time.Now().Add(-time.Nanosecond)
	for _, result := range collectFleetRun(t, startFleetForTest(t, a, t.Context(), expired)) {
		if result.Host == "H1" && result.Status != "unauthorized" || result.Host == "H2" && result.Status != "expired" {
			t.Fatal(result)
		}
	}
	if calls.Load() != 1 {
		t.Fatal("expired preview executed")
	}
}

func interactiveFleetFixture(t *testing.T) (*App, []fleetTarget, int64, *atomic.Int32) {
	t.Helper()
	a, targets, revision := fleetRunFixture(t, 1, func(int, string) string { return "" })
	server := newTestSSHServer(t, "fixture")
	server.cfg.KeyboardInteractiveCallback = func(_ ssh.ConnMetadata, challenge ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
		_, err := challenge("", "", []string{"OTP"}, []bool{false})
		return nil, err
	}
	var exec atomic.Int32
	server.execOutput = func(string) string { exec.Add(1); return "" }
	a.dialConnFn = server.dial
	host := targets[0].host
	host.AuthType = store.AuthInteractive
	host.EncSecretDEK, host.EncSecretData = "", ""
	if err := testCredentialWriter(t, a).UpdateHost(&host); err != nil {
		t.Fatal(err)
	}
	if err := a.store.UpsertKnownHost(&store.KnownHost{HostID: host.ID, KeyType: server.pubKey.Type(), Fingerprint: ssh.FingerprintSHA256(server.pubKey), PublicKeyBase64: base64.StdEncoding.EncodeToString(server.pubKey.Marshal())}); err != nil {
		t.Fatal(err)
	}
	updated, err := a.store.GetHost(host.ID)
	if err != nil {
		t.Fatal(err)
	}
	targets[0], err = a.bindFleetTarget("H1", *updated, nil)
	if err != nil {
		t.Fatal(err)
	}
	return a, targets, revision, &exec
}

func TestFleetStopFromAuthentication(t *testing.T) {
	a, targets, _, exec := interactiveFleetFixture(t)
	if err := a.loadHosts(); err != nil {
		t.Fatal(err)
	}
	a.openInventoryFleet([]int64{targets[0].host.ID})
	d := a.fleet
	view := ui.NewTester(a.View, 960, 640)
	a.reviewFleetPlan(d, fleetRunPlan(targets, "kernel", "disk"), "")
	waitCond(t, 5*time.Second, func() bool { view.Frame(); return d.review != nil && d.review.run != nil }, "review")
	clickNavigation(t, view, "授权 E1")
	clickNavigation(t, view, "授权 E2")
	clickNavigation(t, view, "授权并检查 (2)")
	waitForDrawer(t, a, "authentication challenge", func() bool { return a.jumpServerAuthPrompt() != nil })
	view.Frame()
	clickNavigation(t, view, "停止排障")
	waitCond(t, 5*time.Second, func() bool { view.Frame(); return d.running == nil }, "all checks stopped")
	if exec.Load() != 0 || !d.stopped || len(d.results) != 2 || d.results[1].Status != "cancelled" || d.report == "" {
		t.Fatal("stopped challenge dispatched work", d.results)
	}
}

func TestFleetRunDisableWhileAuthenticating(t *testing.T) {
	a, targets, revision, exec := interactiveFleetFixture(t)
	run := approvedFleetRun(t, a, targets, revision, fleetRunPlan(targets, "kernel", "disk"))
	stream := startFleetForTest(t, a, t.Context(), run)
	waitForDrawer(t, a, "background auth", func() bool { return a.jumpServerAuthPrompt() != nil })
	settings, err := a.store.AISettings(t.Context(), a.vault)
	if err != nil {
		t.Fatal(err)
	}
	settings.Policy = ai.Disabled
	if err := a.store.SaveAISettings(t.Context(), a.vault, settings, nil, true); err != nil {
		t.Fatal(err)
	}
	results := collectFleetRun(t, stream)
	if exec.Load() != 0 || len(results) != 2 || results[1].Status != "invalid" {
		t.Fatal("revoked approval survived", results)
	}
	waitForDrawer(t, a, "cancelled auth", func() bool { return a.jumpServerAuthPrompt() == nil })
}

func holdFleetStore(t *testing.T, a *App, target fleetTarget) func() {
	t.Helper()
	// Occupy the sole SQLite connection without using a test-only store API.
	rec := store.Recording{ID: "fleet-audit-lock", HostID: target.host.ID, StartedAt: time.Now(), FilePath: "test.cast.enc"}
	if err := a.store.CreateEncryptedRecording(t.Context(), a.vault, &rec, bytes.Repeat([]byte{1}, 32)); err != nil {
		t.Fatal(err)
	}
	saved, err := a.store.GetRecording(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	held, release := make(chan struct{}), make(chan struct{})
	finished := make(chan error, 1)
	go func() {
		finished <- a.store.CompleteRecordingRecovery(t.Context(), a.vault, target.vaultRevision, *saved, 1, func() error { close(held); <-release; return nil })
	}()
	select {
	case <-held:
	case err := <-finished:
		t.Fatal("could not hold connection", err)
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("timed out acquiring connection")
	}
	return sync.OnceFunc(func() { close(release); <-finished })
}

func TestFleetRunCancelledAuditHasOneGracePeriod(t *testing.T) {
	a, targets, revision := fleetRunFixture(t, 8, func(int, string) string { return "" })
	run := approvedFleetRun(t, a, targets, revision, fleetRunPlan(targets, "disk", "inode", "kernel"))
	release := holdFleetStore(t, a, targets[0])
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	results := startFleetForTest(t, a, ctx, run)
	cancel()
	waitCond(t, 3*time.Second, func() bool { return len(results) == len(run.items) }, "bounded cancellation audit")
	for result := range results {
		if !result.AuditError || result.Status != "cancelled" {
			t.Fatal("wrong cancellation status", result)
		}
	}
}

// The client clears the handshake deadline immediately before DialTransport
// records CONNECT. Hold the store at that boundary, after host-key lookup.
type fleetHandshakeConn struct {
	net.Conn
	ready, resume chan struct{}
}

func (c *fleetHandshakeConn) SetDeadline(deadline time.Time) error {
	if deadline.IsZero() {
		close(c.ready)
		<-c.resume
	}
	return c.Conn.SetDeadline(deadline)
}

func TestFleetTimeoutDuringConnectAudit(t *testing.T) {
	a, targets, rev := fleetRunFixture(t, 1, func(int, string) string { t.Error("unexpected execution"); return "" })
	run := approvedFleetRun(t, a, targets, rev, fleetRunPlan(targets, "kernel"))
	ready, resume := make(chan struct{}), make(chan struct{})
	dial := a.dialConnFn
	a.dialConnFn = func(ctx context.Context, addr string) (net.Conn, error) {
		conn, err := dial(ctx, addr)
		return &fleetHandshakeConn{conn, ready, resume}, err
	}
	run.timeout = time.Second
	events := startFleetForTest(t, a, t.Context(), run)
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		close(resume)
		t.Fatal("handshake did not finish")
	}
	release := holdFleetStore(t, a, targets[0])
	defer release()
	close(resume)
	select {
	case result := <-events:
		if result.Status != "timeout" || !result.AuditError {
			t.Fatal("connect audit did not respect deadline", result)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("CONNECT waited for the store after the item deadline")
	}
}

func TestFleetStopDuringDisconnectAudit(t *testing.T) {
	started, finish := make(chan struct{}), make(chan struct{})
	defer close(finish)
	a, d := fleetLifecycleTask(t, 1, func(int, string) string {
		close(started)
		<-finish
		return "late"
	})
	authorizeLifecycleChecks(t, a, d)
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("command not submitted")
	}
	release := holdFleetStore(t, a, d.targets[0])
	defer release()
	// A synchronous polling regression must fail the test without hanging it.
	watchdog := time.AfterFunc(4*time.Second, release)
	defer watchdog.Stop()
	// Cancel the source poll while it is still queued for the only connection.
	// Releasing it first can interrupt a SQLite read during app shutdown.
	defer func() {
		checking := d.checking
		a.closeFleet()
		if checking == nil {
			return
		}
		select {
		case <-checking:
		case <-time.After(time.Second):
			t.Error("fleet source poll did not stop before releasing the store")
		}
	}()
	d.nextCheck = time.Time{}
	a.pollFleet(d)
	a.stopFleet(d)
	waitCond(t, 3*time.Second, func() bool { a.pollFleet(d); return d.running == nil }, "disconnect audit grace period")
	if !watchdog.Stop() || a.fleet != d || d.report == "" || len(d.results) != 1 || d.results[0].Status != "unknown" || !d.results[0].AuditError {
		t.Fatal("busy store delayed Stop or lost the interrupted attempt", d.results)
	}
}

func TestFleetRunRechecksTargetsOutsideApprovedSubset(t *testing.T) {
	a, targets, rev := fleetRunFixture(t, 3, func(int, string) string { t.Error("changed task ran"); return "" })
	run := approvedFleetRun(t, a, targets[:2], rev, fleetRunPlan(targets[:1], "kernel"))
	original := run.sources.inventory.Load()
	if original == 0 {
		t.Fatal("preflight did not bind an inventory revision")
	}
	if err := a.store.DeleteHost(targets[2].host.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.verifyFleetSources(t.Context(), run.sources); err != nil || run.sources.inventory.Load() <= original {
		t.Fatal("unrelated inventory edit invalidated selected hosts", err)
	}
	if err := a.store.DeleteKnownHost(targets[1].host.ID); err != nil {
		t.Fatal(err)
	}
	results := collectFleetRun(t, startFleetForTest(t, a, t.Context(), run))
	if len(results) != 1 || results[0].Status != "invalid" {
		t.Fatal("change to another source was missed", results)
	}
}
