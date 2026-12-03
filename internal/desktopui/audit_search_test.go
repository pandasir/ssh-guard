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

func TestAuditSearchPagesAndExportsAppliedFilter(t *testing.T) {
	app := newUnlockedTestApp(t)
	for i := 0; i < 220; i++ {
		app.store.AddAuditLog(1, "fixture", "SFTP_UPLOAD", "INFO", "", "secret-detail")
	}
	app.openAuditModal()
	app.auditSearch.event = "SFTP_UPLOAD"
	app.applyAuditSearch()
	if len(app.auditLogs) != 100 || app.auditSearch.next == nil {
		t.Fatalf("first page: %d", len(app.auditLogs))
	}
	first := app.auditLogs[0].ID
	app.nextAuditPage()
	if len(app.auditLogs) != 100 || app.auditLogs[0].ID == first {
		t.Fatal("next page failed")
	}
	app.previousAuditPage()
	if len(app.auditLogs) != 100 || app.auditLogs[0].ID != first {
		t.Fatal("previous page failed")
	}
	app.beginAuditExport()
	d := app.auditExport
	if d == nil || d.filter.Event != "SFTP_UPLOAD" {
		t.Fatal("export lost applied filter")
	}
	d.path = filepath.Join(t.TempDir(), "audit.csv")
	app.startAuditExport(d)
	waitCond(t, 5*time.Second, func() bool { app.uiMu.Lock(); defer app.uiMu.Unlock(); return app.auditExport == nil }, "audit export")
	data, err := os.ReadFile(d.path)
	if err != nil || len(data) == 0 {
		t.Fatalf("export: %v", err)
	}
}

func TestLockWaitsForAuditExport(t *testing.T) {
	app := newUnlockedTestApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	wasUnlocked := false
	go func() { <-ctx.Done(); wasUnlocked = app.vault.IsUnlocked(); close(done) }()
	app.auditExport = &auditExportDialog{open: true, cancel: cancel, done: done}
	app.LockVault("test")
	if !wasUnlocked || app.vault.IsUnlocked() || app.auditExport != nil {
		t.Fatal("lock did not wait for audit export")
	}
}

func TestRecordingsModalTableFitsAndAuditResetWorks(t *testing.T) {
	app := newUnlockedTestApp(t)
	app.store.AddAuditLog(1, "prod-host", "HOST_CONNECT", "INFO", "127.0.0.1", "ok")
	if err := app.store.CreateRecording(&store.Recording{
		ID:        "rec-fit-001",
		HostID:    1,
		HostName:  "prod-host",
		Format:    "encrypted",
		State:     "complete",
		StartedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := app.store.FinishRecording("rec-fit-001", time.Now(), 2048); err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(app.View, 1280, 820)
	app.openRecordingsModal()
	tester.Frame()
	if !tester.HasText("2.0 KB") {
		t.Fatalf("expected human-readable size in recordings table, got %v", tester.Texts())
	}
	replayBox, ok := tester.Find("回放")
	if !ok {
		t.Fatal("missing 回放 button in recordings table")
	}
	exportBox, ok := tester.Find("导出")
	if !ok {
		t.Fatal("missing 导出 button in recordings table")
	}
	if exportBox.X+exportBox.W > 1280 {
		t.Fatalf("export button clipped outside viewport: %+v", exportBox)
	}
	if replayBox.W <= 0 || exportBox.W <= 0 {
		t.Fatalf("invalid action button bounds: replay=%+v export=%+v", replayBox, exportBox)
	}

	app.openAuditModal()
	app.auditSearch.event = "NO_SUCH_EVENT"
	app.applyAuditSearch()
	tester.Frame()
	if !tester.HasText("第 1 页") || !tester.HasText("重置") {
		t.Fatalf("expected page indicator and reset button, got %v", tester.Texts())
	}
	if err := tester.Click("重置"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if len(app.auditLogs) == 0 {
		t.Fatal("reset did not restore unfiltered audit logs")
	}
}
