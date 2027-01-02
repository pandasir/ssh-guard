package desktopui

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ssh-guard/internal/ai"

	"github.com/egoist/mygo/ui"
)

func fleetReportFixture(t *testing.T) (*App, *fleetDialog) {
	t.Helper()
	app, targets, _ := fleetRunFixture(t, 2, func(int, string) string {
		t.Error("report triggered SSH execution")
		return ""
	})
	if err := app.loadHosts(); err != nil {
		t.Fatal(err)
	}
	app.openInventoryFleet([]int64{targets[0].host.ID, targets[1].host.ID})
	d := app.fleet
	if d == nil || len(d.hosts) != 2 {
		t.Fatal("missing task scope")
	}
	d.results = []ai.FleetResult{
		{TaskID: d.id, ID: "E1", Host: "H1", Check: "disk", Step: 1, Attempt: 1, Version: 1, At: d.started, Status: "success",
			Output: "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/private 100 96 4 96% /\n/dev/volume 200 50 150 25% /worker-0/data\n"},
		{TaskID: d.id, ID: "E2", Host: "H2", Check: "disk", Step: 1, Attempt: 1, Version: 1, At: d.started, Status: "timeout"},
		{TaskID: d.id, ID: "E3", Host: "H1", Check: "inode", Step: 2, Attempt: 1, Version: 1, At: d.started, Status: "cancelled"},
	}
	d.advice = []ai.FleetAdvice{{Host: "H1", ID: "E1", Linked: true, Analysis: "Inspect worker-0.example", Impact: "token=private-value"}}
	d.stopped, d.modelError = true, true
	app.updateFleetResults(d)
	return app, d
}

// Simulate only the native path picker. The real confirmation and publication
// must still run against the captured report and original file identity.
func pickFleetExport(t *testing.T, app *App, d *fleetDialog, path string) *fleetExport {
	t.Helper()
	ctx, cancel := context.WithCancel(d.ctx)
	e := &fleetExport{ctx: ctx, cancel: cancel, markdown: d.report}
	d.export = e
	app.fleetPathChosen(d, e, path, nil)
	if d.export != e || e.path != path || e.writing != nil {
		t.Fatal("selection failed or published without confirmation", d.err)
	}
	return e
}

func TestFleetExportReviewedReport(t *testing.T) {
	app, d := fleetReportFixture(t)
	view := ui.NewTester(app.View, 960, 640)
	view.Frame()
	clickNavigation(t, view, "运维报告")
	view.Frame()
	if d.page != fleetReportPage || !view.HasText("报告预览") || !view.HasText("导出 Markdown…") {
		t.Fatal("missing review or export action", view.Texts())
	}
	reviewed := d.report
	for _, part := range []string{"可比 1/2", "H1 · 96% · E1 · L2", "E2 · H2", "超时", "已取消", "用户已停止任务", "模型请求失败", "原始值和可用备份"} {
		if !strings.Contains(reviewed, part) {
			t.Fatalf("missing %q from stopped task", part)
		}
	}
	for _, secret := range []string{"worker-0", "worker-1", "/dev/private", "private-value", "Filesystem"} {
		if strings.Contains(reviewed, secret) {
			t.Fatal("report exposed host details, a secret or raw output")
		}
	}
	path := filepath.Join(t.TempDir(), "report.md")
	pickFleetExport(t, app, d, path)
	view.Frame()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("export visible before confirmation", err)
	}
	clickNavigation(t, view, "确认明文导出")
	waitCond(t, 4*time.Second, func() bool { view.Frame(); return d.export == nil }, "fleet report export")
	data, err := os.ReadFile(path)
	if err != nil || string(data) != reviewed || d.err != "" {
		t.Fatal("published bytes differ from approved Markdown", err, d.err)
	}
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("export permissions were not private", err)
	}
}

func TestFleetExportConflictsAndCleanup(t *testing.T) {
	for _, action := range []string{"overwrite", "replace destination", "change report", "cancel", "lock"} {
		t.Run(action, func(t *testing.T) {
			app, d := fleetReportFixture(t)
			d.page = fleetReportPage
			dir := t.TempDir()
			path := filepath.Join(dir, "existing.md")
			want := "original"
			if err := os.WriteFile(path, []byte(want), 0600); err != nil {
				t.Fatal(err)
			}
			export := pickFleetExport(t, app, d, path)
			if export.original == nil {
				t.Fatal("overwrite destination not bound")
			}
			app.startFleetExport(d)
			staged := func() bool {
				paths, err := filepath.Glob(filepath.Join(dir, ".ssh-guard-summary-*"))
				if err != nil {
					t.Fatal(err)
				}
				return len(paths) != 0
			}
			waitCond(t, 3*time.Second, staged, "temporary Markdown")
			switch action {
			case "overwrite":
				want = d.report
			case "replace destination":
				if err := os.Rename(path, path+".previous"); err != nil {
					t.Fatal(err)
				}
				want = "replacement"
				if err := os.WriteFile(path, []byte(want), 0600); err != nil {
					t.Fatal(err)
				}
			case "change report":
				d.report = "later report"
			case "cancel":
				d.cancelExport()
			case "lock":
				app.LockVault("fixture")
				if app.fleet != nil || d.report != "" || d.results != nil {
					t.Fatal("lock retained task contents")
				}
			}
			waitCond(t, 3*time.Second, func() bool { app.pollFleetExport(d); return d.export == nil }, "report settled")
			app.awaitTeardowns(3 * time.Second)
			app.fleetPathChosen(d, export, path, nil)
			if data, err := os.ReadFile(path); err != nil || string(data) != want || d.export != nil || staged() {
				t.Fatal("stale publication, changed original or leftover plaintext staging file", err)
			}
			if (action == "replace destination" || action == "change report") && d.err == "" {
				t.Fatal("missing export conflict feedback")
			}
		})
	}
}
