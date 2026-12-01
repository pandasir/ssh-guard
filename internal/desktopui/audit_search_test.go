package desktopui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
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
