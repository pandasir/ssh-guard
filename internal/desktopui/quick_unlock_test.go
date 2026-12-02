package desktopui

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type quickTestPlatform struct {
	mu                sync.Mutex
	boot, state       string
	now               time.Duration
	clockErr, authErr error
	keys              map[string][]byte
	reads             int
	started           chan struct{}
}

func (p *quickTestPlatform) clockNow() (string, time.Duration, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.boot, p.now, p.clockErr
}

func (p *quickTestPlatform) biometry() (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state, nil
}

func (p *quickTestPlatform) protect(_ context.Context, id string, key []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.keys[id] = bytes.Clone(key)
	return nil
}

func (p *quickTestPlatform) unprotect(ctx context.Context, id string) ([]byte, error) {
	p.mu.Lock()
	p.reads++
	key, err, started := bytes.Clone(p.keys[id]), p.authErr, p.started
	p.mu.Unlock()
	if started != nil {
		close(started)
		<-ctx.Done()
	}
	// Return a late success even after cancellation to exercise the UI guard.
	if err != nil {
		return nil, err
	}
	if key == nil {
		return nil, errQuickMissing
	}
	return key, nil
}

func (p *quickTestPlatform) remove(id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.keys, id)
	return nil
}

func TestTouchIDQuickUnlockLifecycle(t *testing.T) {
	const password = "quick-unlock-fixture"
	app, err := NewApp(Options{DataDir: t.TempDir(), SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Shutdown)
	platform := &quickTestPlatform{boot: "boot-1", state: "set-1", now: time.Hour, keys: make(map[string][]byte)}
	app.quickPlatform, app.quickScope = platform, quickUnlockScope(app.dataDir)
	app.unlockPass, app.unlockConfirm = password, password
	app.submitUnlock()
	if !app.unlocked {
		t.Fatal(app.unlockErr)
	}
	tester := ui.NewTester(app.View, 1200, 850)
	if tester.HasText("使用 Touch ID 解锁") {
		t.Fatal("quick unlock available before opt-in")
	}
	if err := app.enrollQuickUnlock(t.Context(), "incorrect password"); err == nil || platform.reads != 0 {
		t.Fatal("incorrect password reached platform authentication")
	}
	platform.authErr = errors.New("user canceled")
	if err := app.enrollQuickUnlock(t.Context(), password); err == nil || len(platform.keys) != 0 {
		t.Fatal("canceled enrollment left a platform key")
	}
	platform.authErr = nil
	app.openVaultDialog(vaultQuickUnlock)
	d := app.vaultDialog
	d.current = password
	tester.Frame()
	if err := tester.Click("启用 Touch ID"); err != nil {
		t.Fatal(err)
	}
	wait := func(label string) {
		t.Helper()
		waitCond(t, 5*time.Second, func() bool {
			app.uiMu.Lock()
			defer app.uiMu.Unlock()
			return app.quickJob == nil
		}, label)
	}
	wait("enrollment")
	if !app.quickEnabled || d.current != "" || app.vaultDialog != nil {
		t.Fatal("enrollment did not finish")
	}
	app.LockVault("")
	tester.Frame()
	if err := tester.Click("使用 Touch ID 解锁"); err != nil {
		t.Fatal(err)
	}
	wait("Touch ID unlock")
	if !app.unlocked || !app.vault.IsUnlocked() {
		t.Fatal(app.unlockErr)
	}
	platform.mu.Lock()
	platform.now += DefaultMaxLifetime
	platform.mu.Unlock()
	tester.Frame()
	if app.unlocked || app.vault.IsUnlocked() || app.quickReady {
		t.Fatal("quick session exceeded 8 hours")
	}
	app.unlockPass = password
	app.submitUnlock()
	if !app.unlocked || app.quickReady {
		t.Fatal("master login renewed the expired grant")
	}
	if err := app.enrollQuickUnlock(t.Context(), password); err != nil {
		t.Fatal(err)
	}
	app.LockVault("")
	platform.mu.Lock()
	platform.started = make(chan struct{})
	started := platform.started
	platform.mu.Unlock()
	app.startQuickUnlock()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("authentication did not start")
	}
	app.uiMu.Lock()
	app.unlockPass = password
	app.submitUnlock()
	app.LockVault("")
	app.uiMu.Unlock()
	tester.Frame()
	if app.unlocked || app.vault.IsUnlocked() {
		t.Fatal("late authentication unlocked a locked vault")
	}
	platform.mu.Lock()
	platform.started = nil
	platform.state = "set-2"
	reads := platform.reads
	platform.mu.Unlock()
	app.startQuickUnlock()
	wait("changed enrollment")
	if app.unlocked || app.quickEnabled || platform.reads != reads {
		t.Fatal("obsolete biometric enrollment was accepted or retained")
	}
	if _, err := app.store.QuickUnlock(app.quickScope); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestQuickUnlockClockBinding(t *testing.T) {
	platform := &quickTestPlatform{boot: "current", now: time.Hour}
	app := &App{quickPlatform: platform}
	r := store.QuickUnlock{Boot: platform.boot, Verified: platform.now}
	if !app.quickTimeValid(r) {
		t.Fatal("fresh grant is invalid")
	}
	platform.now--
	if app.quickTimeValid(r) {
		t.Fatal("clock went backwards")
	}
	platform.now++
	platform.boot = "rebooted"
	if app.quickTimeValid(r) {
		t.Fatal("grant survived reboot")
	}
	platform.boot = r.Boot
	platform.clockErr = errors.New("untrusted clock")
	if app.quickTimeValid(r) {
		t.Fatal("untrusted clock was accepted")
	}
}

func TestQuickUnlockRotationAndPortableRestore(t *testing.T) {
	const password = "rotate-quick-fixture"
	app, err := NewApp(Options{DataDir: t.TempDir(), SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Shutdown)
	app.quickPlatform = &quickTestPlatform{boot: "boot", state: "set", now: time.Hour, keys: make(map[string][]byte)}
	app.quickScope = quickUnlockScope(app.dataDir)
	app.unlockPass, app.unlockConfirm = password, password
	app.submitUnlock()
	if err := app.enrollQuickUnlock(t.Context(), password); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "backup.sshguard")
	if err := app.store.ExportVault(t.Context(), app.vault, "backup-password", backup); err != nil {
		t.Fatal(err)
	}
	destination, err := store.Open(filepath.Join(t.TempDir(), "restored.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = destination.Close() })
	if err := destination.RestoreVault(t.Context(), backup, "backup-password", "restored-password"); err != nil {
		t.Fatal(err)
	}
	if _, err := destination.QuickUnlock(app.quickScope); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("portable backup included quick unlock", err)
	}
	if err := app.store.RotateVault(t.Context(), app.vault, password, "replacement-password"); err != nil {
		t.Fatal(err)
	}
	if _, err := app.store.QuickUnlock(app.quickScope); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("rotation retained active grant", err)
	}
	if err := app.cleanQuickUnlock(); err != nil {
		t.Fatal(err)
	}
	if len(app.quickPlatform.(*quickTestPlatform).keys) != 0 {
		t.Fatal("rotation cleanup retained platform key")
	}
}
