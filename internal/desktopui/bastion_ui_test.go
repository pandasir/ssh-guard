package desktopui

import (
	"context"
	"testing"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func newUnlockedTestApp(t *testing.T) *App {
	t.Helper()
	app, err := NewApp(Options{
		DataDir:    t.TempDir(),
		SkipLoadVT: true,
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	t.Cleanup(func() { app.Shutdown() })
	meta, err := app.vault.Setup("test-master-password")
	if err != nil {
		t.Fatalf("vault.Setup: %v", err)
	}
	if err := app.store.SaveVaultMeta(meta); err != nil {
		t.Fatalf("SaveVaultMeta: %v", err)
	}
	app.initialized = true
	app.unlocked = true
	_ = app.loadHosts()
	return app
}

func TestBastionHostModalValidationOrderAndPersistence(t *testing.T) {
	app := newUnlockedTestApp(t)

	// Create a bastion host first.
	app.openAddHostModal()
	app.hostModal.name = "prod-bastion"
	app.hostModal.address = "bastion.prod.internal"
	app.hostModal.port = "22"
	app.hostModal.username = "ops"
	app.hostModal.authType = store.AuthPassword
	app.hostModal.password = "bastion-secret"
	app.hostModal.isBastion = true
	app.hostModal.forwardAgent = true
	app.saveHostForm()
	if app.hostOpen || app.hostModal.errMsg != "" {
		t.Fatalf("expected bastion save to succeed, err=%q", app.hostModal.errMsg)
	}
	if len(app.hosts) != 1 || !app.hosts[0].IsBastion || !app.hosts[0].ForwardAgent {
		t.Fatalf("bastion flags not persisted: %+v", app.hosts)
	}
	bastionID := app.hosts[0].ID

	// Validation error on ProxyCommand must preserve pasted password!
	app.openAddHostModal()
	app.hostModal.name = "ssm-node"
	app.hostModal.address = "i-123456"
	app.hostModal.username = "ec2-user"
	app.hostModal.authType = store.AuthPassword
	app.hostModal.password = "keep-me-on-error"
	app.hostModal.routeMode = store.RouteProxyCommand
	app.hostModal.proxyCmdBin = "aws"
	app.hostModal.proxyCmdArgsText = "ssm\n%invalid"
	app.saveHostForm()
	if !app.hostOpen || app.hostModal.errMsg == "" {
		t.Fatal("expected invalid ProxyCommand placeholder to fail validation")
	}
	if app.hostModal.password != "keep-me-on-error" {
		t.Fatalf("non-secret validation error wiped pasted password: %q", app.hostModal.password)
	}

	// Fix ProxyCommand args and save.
	app.hostModal.proxyCmdArgsText = "ssm\nstart-session\n--target\n%h"
	app.saveHostForm()
	if app.hostOpen || app.hostModal.errMsg != "" {
		t.Fatalf("expected valid ProxyCommand host save, err=%q", app.hostModal.errMsg)
	}

	// Save a PTY jump target referencing bastionID with encrypted secondary secret & TOTP.
	app.openAddHostModal()
	app.hostModal.name = "js-db-01"
	app.hostModal.address = "10.0.1.9"
	app.hostModal.username = "dba"
	app.hostModal.authType = store.AuthPassword
	app.hostModal.password = "unused-primary"
	app.hostModal.routeMode = store.RoutePTYJump
	app.hostModal.jumpIDs = []int64{bastionID}
	app.hostModal.applyPTYTemplate(sshproxy.PTYTemplateJumpServerDirect)
	app.hostModal.ptySecret = "second-pass"
	app.hostModal.ptyTOTP = "JBSWY3DPEHPK3PXP"
	app.saveHostForm()
	if app.hostOpen || app.hostModal.errMsg != "" {
		t.Fatalf("expected PTY jump save to succeed, err=%q", app.hostModal.errMsg)
	}
	if app.hostModal.ptySecret != "" || app.hostModal.ptyTOTP != "" {
		t.Fatal("PTY secret inputs were not cleared after save")
	}

	// Verify sidebar bastion filter returns only downstream targets of bastionID.
	app.bastionFilter = bastionID
	filtered := app.filteredHosts()
	if len(filtered) != 1 || filtered[0].Name != "js-db-01" {
		t.Fatalf("expected bastion filter to match only js-db-01, got %+v", filtered)
	}
	app.bastionFilter = 0
	if len(app.filteredHosts()) != 3 {
		t.Fatalf("expected reset bastion filter to show all 3 hosts, got %d", len(app.filteredHosts()))
	}
}

func TestBastionQuickJumpParsingFocusIsolationAndLockCleanup(t *testing.T) {
	u, addr, port, err := parseQuickJumpTarget("ops@10.20.0.8:2222")
	if err != nil || u != "ops" || addr != "10.20.0.8" || port != 2222 {
		t.Fatalf("unexpected parse result: %q %q %d err=%v", u, addr, port, err)
	}
	u, addr, port, err = parseQuickJumpTarget("root@10.20.0.9")
	if err != nil || u != "root" || addr != "10.20.0.9" || port != 22 {
		t.Fatalf("unexpected default-port parse: %q %q %d err=%v", u, addr, port, err)
	}
	if _, _, _, err := parseQuickJumpTarget("missing-user"); err == nil {
		t.Fatal("expected invalid quick-jump target to fail")
	}

	app := newUnlockedTestApp(t)
	app.openAddHostModal()
	app.hostModal.name = "jump-a"
	app.hostModal.address = "jump-a.example"
	app.hostModal.username = "ops"
	app.hostModal.authType = store.AuthPassword
	app.hostModal.password = "pw"
	app.hostModal.isBastion = true
	app.saveHostForm()
	bastionID := app.hosts[0].ID

	// Quick-jump modal must block terminal auto-focus.
	view := ui.NewTester(app.View, 960, 640)
	if err := view.RightClick("选择主机 jump-a"); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem("临时直连"); err != nil {
		t.Fatal(err)
	}
	if app.quickJump.bastionID != bastionID {
		t.Fatal("sidebar quick jump lost source bastion")
	}
	if !app.hasBlockingModal(nil) || app.terminalShouldAutoFocus(nil) {
		t.Fatal("quick-jump modal did not isolate terminal focus")
	}
	app.quickJump.tempPassword = "one-time-pass"

	// Route diagnostics modal must also block terminal auto-focus and cancel on LockVault.
	ctx, cancel := context.WithCancel(context.Background())
	app.routeDiag = &routeDiagState{open: true, running: true, cancel: cancel}
	if !app.hasBlockingModal(nil) || app.terminalShouldAutoFocus(nil) {
		t.Fatal("route-diag modal did not isolate terminal focus")
	}

	// Open save-as-host from an ephemeral tab and verify pre-filled form.
	ephemTab := &SessionTab{
		id:        99,
		kind:      tabKindSSH,
		ephemeral: true,
		host: store.Host{
			ID:           0,
			Name:         "[临时] deploy@10.9.9.9",
			Address:      "10.9.9.9",
			Port:         2200,
			Username:     "deploy",
			AuthType:     store.AuthAgent,
			JumpIDs:      []int64{bastionID},
			GuardEnabled: true,
		},
	}
	app.openSaveEphemeralHostModal(ephemTab)
	if !app.hostOpen || app.hostModal.address != "10.9.9.9" || app.hostModal.port != "2200" || len(app.hostModal.jumpIDs) != 1 || app.hostModal.jumpIDs[0] != bastionID {
		t.Fatalf("openSaveEphemeralHostModal did not pre-fill form: %+v", app.hostModal)
	}

	// LockVault must cancel routeDiag, wipe quickJump tempPassword, and drain JumpPool.
	app.openQuickJumpModal(bastionID)
	app.quickJump.tempPassword = "must-be-wiped"
	app.routeDiag = &routeDiagState{open: true, running: true, cancel: cancel}
	app.LockVault("test-lock")

	if ctx.Err() == nil {
		t.Fatal("LockVault did not cancel active route diagnostics")
	}
	if app.quickJump.open || app.quickJump.tempPassword != "" {
		t.Fatal("LockVault did not close quickJump modal or wipe tempPassword")
	}
	if app.routeDiag != nil {
		t.Fatal("LockVault did not clear routeDiag state")
	}
	if app.jumpPool.ActiveCount() != 0 {
		t.Fatalf("LockVault did not drain jumpPool, active=%d", app.jumpPool.ActiveCount())
	}
}

func TestBastionQuickJumpChoiceByIDAndStaleRoute(t *testing.T) {
	app := newUnlockedTestApp(t)
	writer := testCredentialWriter(t, app)
	host := store.Host{IsBastion: true, Name: "gateway", Username: "ops", Address: "192.0.2.1", Port: 22, AuthType: store.AuthAgent}
	first, err := writer.CreateHost(&host)
	if err != nil {
		t.Fatal(err)
	}
	second, err := writer.CreateHost(&host)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.loadHosts(); err != nil {
		t.Fatal(err)
	}
	pending := store.Host{ID: 88, Name: "pending", IsBastion: true, AuthType: store.AuthPending}
	app.hosts = append([]store.Host{pending}, app.hosts...)
	app.openQuickJumpModal(pending.ID)
	if app.quickJump.open {
		t.Fatal("pending bastion opened quick jump")
	}
	app.openQuickJumpModal(first)
	view := ui.NewTester(app.View, 960, 640)
	clickNavigation(t, view, "选择跳板机")
	labels := app.inventoryLabels()
	if labels[first] == labels[second] || len(view.Menu()) != 2 {
		t.Fatalf("ambiguous or pending choice: %v", view.Menu())
	}
	if err := view.ChooseMenuItem(labels[second]); err != nil {
		t.Fatal(err)
	}
	if app.quickJump.bastionID != second {
		t.Fatal("same-endpoint choice lost its saved ID")
	}
	host.ID = second
	host.RoutePending = true
	if err := writer.UpdateHost(&host); err != nil {
		t.Fatal(err)
	}
	app.quickJump.targetInput = "ops@192.0.2.20"
	app.submitQuickJump()
	if len(app.tabs) != 0 || app.quickJump.bastionID != 0 || app.quickJump.errMsg == "" {
		t.Fatal("stale route accepted or silently redirected")
	}
	if len(app.bastionHosts()) != 2 || len(app.connectableBastions()) != 1 {
		t.Fatal("pending bastions must remain available for inventory filtering only")
	}
}

func TestHostModalCredentialErrorPreservesSecrets(t *testing.T) {
	app := newUnlockedTestApp(t)
	app.platform = "windows/amd64"
	app.openAddHostModal()
	app.hostModal.name = "bad-agent"
	app.hostModal.address = "10.0.0.5"
	app.hostModal.username = "ops"
	app.hostModal.authType = store.AuthAgent
	app.hostModal.agentProvider = store.AgentPageant
	app.hostModal.agentPipe = "invalid-pipe-path"
	app.hostModal.ptySecret = "keep-pty-secret"
	app.hostModal.ptyTOTP = "JBSWY3DPEHPK3PXP"
	app.saveHostForm()
	if !app.hostOpen || app.hostModal.errMsg == "" {
		t.Fatal("expected invalid Pageant pipe validation failure")
	}
	if app.hostModal.ptySecret != "keep-pty-secret" || app.hostModal.ptyTOTP != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("credential error wiped PTY secrets: ptySecret=%q ptyTOTP=%q", app.hostModal.ptySecret, app.hostModal.ptyTOTP)
	}
}
