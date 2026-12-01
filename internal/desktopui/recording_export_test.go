package desktopui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func TestRecordingExportConfirmationAndLockCancellation(t *testing.T) {
	app, err := NewApp(Options{DataDir: t.TempDir(), SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.unlockPass, app.unlockConfirm = "recording-test-password", "recording-test-password"
	app.submitUnlock()
	dir := t.TempDir()
	source, destination := filepath.Join(dir, "source.cast"), filepath.Join(dir, "target.cast")
	content := []byte("{\"version\":2,\"width\":80,\"height\":24}\n")
	if err := os.WriteFile(source, content, 0600); err != nil {
		t.Fatal(err)
	}
	d := &recordingExportDialog{recording: store.Recording{ID: "test", FilePath: source, Format: "cast"}, path: destination, open: true}
	app.recordingExport = d
	screen := ui.NewTester(app.View, 1000, 700)
	screen.Frame()
	if !screen.HasText("导出明文录像") || !screen.HasText("确认导出") {
		t.Fatal("confirmation missing")
	}
	if _, err := os.Stat(destination); !os.IsNotExist(err) {
		t.Fatal("export started before confirmation")
	}
	app.startRecordingExport(d)
	waitCond(t, 3*time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		return app.recordingExport == nil
	}, "recording export")
	got, err := os.ReadFile(destination)
	if err != nil || string(got) != string(content) {
		t.Fatalf("export failed: %v", err)
	}
	app.recordingExport = &recordingExportDialog{open: true, picking: true}
	app.LockVault("test")
	if app.recordingExport != nil {
		t.Fatal("lock retained export dialog")
	}
}

func TestLockWaitsForRecordingExport(t *testing.T) {
	app, err := NewApp(Options{DataDir: t.TempDir(), SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.unlockPass, app.unlockConfirm = "recording-test-password", "recording-test-password"
	app.submitUnlock()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	wasUnlocked := false
	go func() { <-ctx.Done(); wasUnlocked = app.vault.IsUnlocked(); close(done) }()
	app.recordingExport = &recordingExportDialog{open: true, cancel: cancel, done: done}
	app.LockVault("test")
	if !wasUnlocked || app.vault.IsUnlocked() || app.recordingExport != nil {
		t.Fatal("lock did not cancel and wait for export before clearing the vault")
	}
}
