package desktopui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ssh-guard/internal/crypto"

	"github.com/egoist/mygo/ui"
)

func TestVaultDesktopActionsAndCancellation(t *testing.T) {
	app, err := NewApp(Options{DataDir: t.TempDir(), SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.appMenu = app.buildAppMenu("linux")
	screen := ui.NewTester(app.View, 1280, 820)
	menu := func(id string, want bool) {
		t.Helper()
		app.syncAppMenu()
		if app.appMenu.ItemByID(id).IsEnabled() != want {
			t.Fatalf("menu %s enabled state differs from %v", id, want)
		}
	}
	menu(menuIDVaultRestore, true)
	menu(menuIDVaultExport, false)
	menu(menuIDVaultRotate, false)
	if !screen.HasText("从加密备份恢复") {
		t.Fatal("initial setup has no restore action")
	}
	app.openVaultDialog(vaultRestore)
	d := app.vaultDialog
	d.path, d.current, d.next, d.confirm = "source.sshguard", "backup-fixture", "target-fixture", "target-fixture"
	screen.Frame()
	if !screen.HasText("恢复加密备份") || !screen.HasText("备份密码") {
		t.Fatal("restore fields did not render")
	}
	app.cancelVaultAction(d)
	if d.current != "" || d.next != "" || d.confirm != "" || d.inputKey == 0 || app.vaultDialog != nil {
		t.Fatal("cancel left input values or an active dialog")
	}
	app.unlockPass, app.unlockConfirm = "initial-fixture", "initial-fixture"
	app.submitUnlock()
	menu(menuIDVaultRestore, false)
	menu(menuIDVaultExport, true)
	menu(menuIDVaultRotate, true)

	path := filepath.Join(t.TempDir(), "vault.sshguard")
	app.openVaultDialog(vaultExport)
	d = app.vaultDialog
	d.path, d.next, d.confirm = path, "offline-fixture", "offline-fixture"
	app.startVaultAction(d)
	waitVaultDialog(t, app)
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	app.openVaultDialog(vaultRotate)
	d = app.vaultDialog
	d.current, d.next, d.confirm = "initial-fixture", "rotated-fixture", "rotated-fixture"
	app.startVaultAction(d)
	waitVaultRotation(t, app)
	if app.unlocked || app.vault.IsUnlocked() {
		t.Fatal("password rotation did not return to the locked state")
	}
	menu(menuIDVaultExport, false)
	menu(menuIDVaultRestore, false)
	menu(menuIDVaultRotate, false)
	screen.Frame()
	if !screen.HasText("解锁凭证保险库") || screen.HasText("从加密备份恢复") {
		t.Fatal("initialized lock screen offers unexpected actions")
	}
	other, err := NewApp(Options{DataDir: t.TempDir(), SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Shutdown()
	other.openVaultDialog(vaultRestore)
	d = other.vaultDialog
	d.path, d.current, d.next, d.confirm = path, "offline-fixture", "restored-fixture", "restored-fixture"
	other.startVaultAction(d)
	waitVaultDialog(t, other)
	if !other.initialized || other.unlocked || other.vault.IsUnlocked() {
		t.Fatal("restore did not return to the unlock screen")
	}
	other.unlockPass = "restored-fixture"
	other.submitUnlock()
	if !other.unlocked {
		t.Fatalf("new master password did not unlock restored vault: %q", other.unlockErr)
	}
}

func TestRotationDrainsPendingDialBeforeClearingVault(t *testing.T) {
	app, err := NewApp(Options{DataDir: t.TempDir(), SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.unlockPass, app.unlockConfirm = "initial-fixture", "initial-fixture"
	app.submitUnlock()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	vaultUnlockedAtDrain := make(chan bool, 1)
	go func() { <-ctx.Done(); vaultUnlockedAtDrain <- app.vault.IsUnlocked(); close(done) }()
	app.tabs = append(app.tabs, &SessionTab{id: 1, kind: tabKindSSH, dialCancel: cancel, dialDone: done})
	app.openVaultDialog(vaultRotate)
	d := app.vaultDialog
	d.current, d.next, d.confirm = "wrong-password", "rotated-fixture", "rotated-fixture"
	app.startVaultAction(d)
	waitCond(t, 8*time.Second, func() bool { app.uiMu.Lock(); defer app.uiMu.Unlock(); return d.done == nil && d.err != "" }, "incorrect password")
	if len(app.tabs) != 1 {
		t.Fatal("incorrect password closed an active tab")
	}
	d.current, d.next, d.confirm = "initial-fixture", "rotated-fixture", "rotated-fixture"
	app.startVaultAction(d)
	waitVaultRotation(t, app)
	if !<-vaultUnlockedAtDrain {
		t.Fatal("vault was cleared before pending dial drained")
	}
	if len(app.tabs) != 0 || app.vault.IsUnlocked() {
		t.Fatal("rotation did not close sessions and lock vault")
	}
}

func TestVaultRotationWaitsForAsyncTeardownAndCanCancel(t *testing.T) {
	app := newUnlockedTestApp(t)
	app.openVaultDialog(vaultRotate)
	d := app.vaultDialog
	done := make(chan struct{})
	defer close(done)
	app.trackTeardown(func() { <-done })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- app.prepareVaultRotation(ctx, d) }()
	waitCond(t, time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		return d.prepared
	}, "rotation ready to drain sessions")
	select {
	case err := <-result:
		t.Fatalf("rotation proceeded before teardown: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("rotation returned %v after cancellation", err)
		}
	case <-time.After(time.Second):
		t.Fatal("rotation could not be canceled during teardown")
	}
}

func waitVaultDialog(t *testing.T, app *App) {
	t.Helper()
	waitCond(t, 8*time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		d := app.vaultDialog
		if d != nil && d.err != "" {
			t.Fatal(d.err)
		}
		return d == nil
	}, "vault action completion")
}

// waitVaultRotation waits for both dialog closure and LockVault completion.
// In headless tests LockVault temporarily releases uiMu while draining
// teardowns after closeVaultDialog clears app.vaultDialog.
func waitVaultRotation(t *testing.T, app *App) {
	t.Helper()
	waitCond(t, 8*time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		d := app.vaultDialog
		if d != nil && d.err != "" {
			t.Fatal(d.err)
		}
		return d == nil && !app.unlocked && !app.vault.IsUnlocked()
	}, "vault rotation completion")
}

func TestLockVaultWaitsForActiveVaultDialogBeforeZeroizingKEK(t *testing.T) {
	app, err := NewApp(Options{DataDir: t.TempDir(), SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.unlockPass, app.unlockConfirm = "initial-fixture", "initial-fixture"
	app.submitUnlock()
	if !app.vault.IsUnlocked() {
		t.Fatal("vault did not unlock")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	vaultWasUnlockedDuringCancel := false
	go func() {
		<-ctx.Done()
		vaultWasUnlockedDuringCancel = app.vault.IsUnlocked()
		close(done)
	}()
	app.vaultDialog = &vaultDialog{action: vaultExport, open: true, cancel: cancel, done: done}
	app.LockVault("test")
	if !vaultWasUnlockedDuringCancel {
		t.Fatal("vault was locked/zeroized before active vault dialog goroutine exited")
	}
	if app.vault.IsUnlocked() || app.vaultDialog != nil {
		t.Fatal("LockVault did not clear vault and dialog")
	}
}

func TestTerminalShouldAutoFocusYieldsToAllNewModals(t *testing.T) {
	app, err := NewApp(Options{DataDir: t.TempDir(), SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	tab := &SessionTab{}
	if !app.terminalShouldAutoFocus(tab) {
		t.Fatal("expected terminal auto-focus when no modal is open")
	}
	cases := []struct {
		name  string
		setup func()
		reset func()
	}{
		{"vaultDialog", func() { app.vaultDialog = &vaultDialog{open: true} }, func() { app.vaultDialog = nil }},
		{"hostLabels", func() { app.hostLabels.open = true }, func() { app.hostLabels.open = false }},
		{"hostImport", func() { app.hostImport = &hostImportState{open: true} }, func() { app.hostImport = nil }},
		{"sshKeyEditor", func() { app.sshKeyEditor = &sshKeyEditor{open: true} }, func() { app.sshKeyEditor = nil }},
		{"forwardPanel", func() { app.forwardPanel = &forwardPanel{open: true} }, func() { app.forwardPanel = nil }},
		{"authPrompt", func() { tab.authPrompt = &authChallengeDialog{} }, func() { tab.authPrompt = nil }},
	}
	for _, tc := range cases {
		tc.setup()
		if app.terminalShouldAutoFocus(tab) {
			t.Fatalf("terminalShouldAutoFocus did not yield to %s", tc.name)
		}
		tc.reset()
	}
}

func TestVaultRestoreErrorCopyNamesBackupPassword(t *testing.T) {
	app, err := NewApp(Options{DataDir: t.TempDir(), SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()

	app.openVaultDialog(vaultRestore)
	d := app.vaultDialog
	d.path = "backup.sshguard"
	d.current, d.next, d.confirm = "", "new-password-1", "new-password-1"
	app.startVaultAction(d)
	if !strings.Contains(d.err, "备份密码") {
		t.Fatalf("empty restore password error = %q, want backup password prompt", d.err)
	}

	app.finishVaultAction(d, crypto.ErrInvalidMasterKey)
	if !strings.Contains(d.err, "备份密码") {
		t.Fatalf("invalid restore password error = %q, want backup password error", d.err)
	}
}

func TestVaultDialogValidationPreservesInputs(t *testing.T) {
	app := newUnlockedTestApp(t)
	app.openVaultDialog(vaultRotate)
	d := app.vaultDialog
	d.current, d.next, d.confirm = "test-master-password", "new-pass-1", "mismatch"
	app.startVaultAction(d)
	if d.err == "" {
		t.Fatal("expected mismatch validation error")
	}
	if d.current != "test-master-password" || d.next != "new-pass-1" || d.confirm != "mismatch" {
		t.Fatalf("local validation wiped vault inputs: current=%q next=%q confirm=%q", d.current, d.next, d.confirm)
	}
}
