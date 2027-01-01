package desktopui

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func TestBatchOutcomeRequiresAttention(t *testing.T) {
	app, _, panel := transferPanelFixture()
	for _, test := range []struct {
		state          sshproxy.BatchItemState
		level, message string
	}{
		{sshproxy.BatchComplete, "success", "完成"},
		{sshproxy.BatchFailed, "error", "失败"},
		{sshproxy.BatchCanceled, "warning", "取消"},
		{sshproxy.BatchSkipped, "warning", "查看"},
		{sshproxy.BatchUnknown, "warning", "核对目标"},
	} {
		app.showBatchOutcome(panel, []sshproxy.SFTPBatchResult{{State: sshproxy.BatchComplete}, {State: test.state}})
		toast := app.pendingToasts[len(app.pendingToasts)-1]
		if toast.Type != test.level || !strings.Contains(toast.Title, test.message) {
			t.Fatalf("state %v generated %q (%s)", test.state, toast.Title, toast.Type)
		}
	}
}

func TestBatchPreflightEscapeAndClose(t *testing.T) {
	app, tab, panel := transferPanelFixture()
	b := &sftpBatchDialog{open: true, upload: true, dir: panel.list.Path}
	panel.batch = b
	cancelCount := 0
	task := panel.beginTransferTask(func() { cancelCount++ }, true)
	view := ui.NewTester(app.renderWorkspace, 1280, 820)
	view.Frame()
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if !b.open || !task.confirmClose || cancelCount != 0 || !view.HasText("继续检查") {
		t.Fatalf("batch dialog bypassed confirmation: %v", view.Texts())
	}
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if !b.open || task.confirmClose || cancelCount != 0 || !panel.busy {
		t.Fatal("escape in batch dismissal stopped the check")
	}
	if err := view.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	app.finishTransferCheck(tab, panel, task, func() { t.Fatal("cancelled check ran review") })
	if task.deferredCheck == nil || !panel.busy {
		t.Fatal("batch preflight was not held")
	}
	if err := view.Click("取消并关闭"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if cancelCount != 1 || tab.remoteFiles != nil || task.deferredCheck != nil {
		t.Fatal("batch cancellation left a live result")
	}
}

func TestBatchCloseOnlyCancelsMatchingTask(t *testing.T) {
	app, tab, panel := transferPanelFixture()
	old := panel.beginTransferTask(func() { t.Fatal("completed task was cancelled") }, false)
	app.toggleRemoteFiles(tab)
	app.finishTransferTask(tab, panel, old, false)
	if tab.remoteFiles == nil || old.confirmClose {
		t.Fatal("old close survived transfer completion")
	}
	cancelCount := 0
	next := panel.beginTransferTask(func() { cancelCount++ }, false)
	panel.batch = &sftpBatchDialog{running: true, plan: &sshproxy.SFTPBatchPlan{Items: []sshproxy.SFTPBatchItem{{Relative: "a.txt"}}}}
	app.toggleRemoteFiles(tab)
	app.answerDrawerClose(tab, panel, old, true)
	if cancelCount != 0 || !next.confirmClose {
		t.Fatal("late answer cancelled a new task")
	}
	view := ui.NewTester(app.renderWorkspace, 1280, 820)
	view.Frame()
	if err := view.Click("取消并关闭"); err != nil {
		t.Fatal(err)
	}
	if !panel.batch.cancelling || cancelCount != 1 {
		t.Fatal("expected a single cancellation of the original batch")
	}
	panel.batch.running = false
	panel.batch.results = []sshproxy.SFTPBatchResult{{State: sshproxy.BatchUnknown, Detail: "check /srv/a.txt", Item: sshproxy.SFTPBatchItem{Target: "/srv/a.txt", Relative: "a.txt"}}}
	app.finishTransferTask(tab, panel, next, batchNeedsReview(panel.batch.results))
	if tab.remoteFiles != panel || panel.busy {
		t.Fatal("unknown result was discarded")
	}
	view.Frame()
	if err := view.Click("批次结果"); err != nil {
		t.Fatal(err)
	}
	if !view.HasText("状态未知") || !view.HasText("check /srv/a.txt") {
		t.Fatalf("missing details: %v", view.Texts())
	}
}

func TestBatchTransferCompletesOnOriginalPane(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX paths")
	}
	// macOS places temporary files under /var, a link to /private/var.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dest, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	app, tab := newEditorTestApp(t, dir)
	panel := &remoteFilePanel{live: tab.conn.liveSession(), list: sshproxy.RemoteDirectory{Path: dir}}
	b := &sftpBatchDialog{open: true, dir: dir}
	panel.batch = b
	app.runUI(func() {
		tab.remoteFiles = panel
		app.planSFTPBatch(tab, panel, b, sshproxy.SFTPBatchSelection{RemoteDir: dir, LocalDestination: dest, RemoteNames: []string{"a.txt"}})
		app.toggleRemoteFiles(tab)
	})
	waitForDrawer(t, app, "batch preflight", func() bool { return panel.task != nil && panel.task.deferredCheck != nil })
	app.runUI(func() {
		app.answerDrawerClose(tab, panel, panel.task, false)
		if b.plan == nil || b.err != "" {
			t.Fatalf("preflight failed: %s", b.err)
		}
		gate := make(chan struct{})
		b.pause.Store(&gate)
		app.runSFTPBatch(tab, panel, b)
		app.addWorkspaceTab(&SessionTab{id: 990, kind: tabKindLocal, title: "local"})
	})
	app.runUI(app.openTransferQueue)
	queueView := ui.NewTester(app.View, 960, 640)
	queueView.Frame()
	if !queueView.HasText("继续") || !queueView.HasText("取消批次") {
		t.Fatalf("missing background batch controls: %v", queueView.Texts())
	}
	clickNavigation(t, queueView, "继续")
	queueView.Key(0, ui.KeyEscape)
	waitForDrawer(t, app, "background batch", func() bool { return !panel.busy })
	if len(b.results) != 1 || b.results[0].State != sshproxy.BatchComplete || app.activeSessionTab().remoteFiles != nil {
		t.Fatalf("wrong task result or pane: %v", b.results)
	}
	if data, err := os.ReadFile(filepath.Join(dest, "a.txt")); err != nil || string(data) != "fixture" {
		t.Fatalf("expected download at original destination: %q, %v", data, err)
	}
	app.runUI(func() { app.activatePane(tab) })
	view := ui.NewTester(app.View, 1280, 820)
	view.Frame()
	if !view.HasText("批次结果") {
		t.Fatal("completed transfer not shown on original pane")
	}
}

func TestBatchPickerRejectsStaleSelection(t *testing.T) {
	for _, change := range []string{"tab", "directory", "connection", "lock", "cancel"} {
		t.Run(change, func(t *testing.T) {
			live := new(sshproxy.LiveSession)
			b := &sftpBatchDialog{open: true, upload: true, dir: "/selected", gen: 7}
			panel := &remoteFilePanel{live: live, list: sshproxy.RemoteDirectory{Path: b.dir}, listGen: b.gen, batch: b}
			tab := &SessionTab{id: 1, status: "connected", conn: &TabConn{live: live}, remoteFiles: panel}
			app := &App{unlocked: true, tabs: []*SessionTab{tab, {id: 2}}}
			switch change {
			case "tab":
				app.activeTab = 1
			case "directory":
				panel.listGen++
			case "connection":
				tab.conn.live = new(sshproxy.LiveSession)
			case "lock":
				app.unlocked = false
			case "cancel":
				panel.batch = nil
			}
			app.finishBatchPicker(tab, panel, b, []string{"/tmp/old-file"}, nil, nil)
			if panel.busy || len(b.locals) != 0 {
				t.Fatal("stale batch picker retained a selection")
			}
			if change != "lock" && change != "cancel" && !strings.Contains(panel.status, "原会话或目录") {
				t.Fatalf("missing stale selection feedback: %q", panel.status)
			}
		})
	}
}

func TestBatchUploadRemoveNonLastItemDoesNotPanic(t *testing.T) {
	live := new(sshproxy.LiveSession)
	b := &sftpBatchDialog{
		open:   true,
		upload: true,
		dir:    "/remote",
		locals: []string{"/tmp/first.txt", "/tmp/second.txt", "/tmp/third.txt"},
	}
	panel := &remoteFilePanel{live: live, list: sshproxy.RemoteDirectory{Path: "/remote"}, batch: b}
	tab := &SessionTab{id: 1, status: "connected", conn: &TabConn{live: live}, remoteFiles: panel}
	app := &App{unlocked: true, tabs: []*SessionTab{tab}}

	screen := ui.NewTester(func(c *ui.Context) {
		app.renderSFTPBatchDialog(c, tab, panel)
	}, 900, 700)
	if !screen.HasText("/tmp/first.txt") || !screen.HasText("/tmp/third.txt") {
		t.Fatal("batch upload local paths did not render")
	}
	screen.Click("移除")
	screen.Frame()
	if !slices.Equal(b.locals, []string{"/tmp/second.txt", "/tmp/third.txt"}) {
		t.Fatalf("locals after removing first item = %v", b.locals)
	}
}

func TestBatchSelectAllVisibleOnlyAndReviewAndLocalizedResults(t *testing.T) {
	live := new(sshproxy.LiveSession)
	panel := &remoteFilePanel{
		live:        live,
		batchMode:   true,
		filterQuery: "app",
		showHidden:  false,
		list: sshproxy.RemoteDirectory{
			Path: "/srv",
			Entries: []fs.FileInfo{
				fakeFileInfo{name: ".env", size: 12, mode: 0o600},
				fakeFileInfo{name: "app.log", size: 100, mode: 0o644},
				fakeFileInfo{name: "other.log", size: 100, mode: 0o644},
			},
		},
	}
	tab := &SessionTab{id: 1, kind: tabKindSSH, status: "connected", conn: &TabConn{live: live}, host: store.Host{Name: "web"}, remoteFiles: panel}
	app := &App{unlocked: true, tabs: []*SessionTab{tab}}

	tester := ui.NewTester(app.renderWorkspace, 1180, 760)
	tester.Frame()
	if err := tester.Click("全选"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if len(panel.batchSelected) != 1 || !panel.batchSelected["app.log"] || panel.batchSelected[".env"] || panel.batchSelected["other.log"] {
		t.Fatalf("select-all selected non-visible entries: %v", panel.batchSelected)
	}

	// Review supports bulk overwrite toggle and "返回修改" back to locals without wiping locals.
	b := &sftpBatchDialog{
		open:     true,
		upload:   true,
		dir:      "/srv",
		locals:   []string{"/tmp/a.txt", "/tmp/b.txt"},
		approved: make(map[string]bool),
		plan: &sshproxy.SFTPBatchPlan{
			Items: []sshproxy.SFTPBatchItem{
				{Relative: "a.txt", Target: "/srv/a.txt", Conflict: true},
				{Relative: "b.txt", Target: "/srv/b.txt", Conflict: true},
			},
		},
		inspect: []int{0, 1},
	}
	panel.batch = b
	dialogTester := ui.NewTester(func(c *ui.Context) {
		app.renderSFTPBatchDialog(c, tab, panel)
	}, 900, 700)
	dialogTester.Frame()
	if err := dialogTester.Click("全部允许覆盖"); err != nil {
		t.Fatal(err)
	}
	dialogTester.Frame()
	if !b.approved["/srv/a.txt"] || !b.approved["/srv/b.txt"] {
		t.Fatalf("bulk overwrite toggle did not approve all conflicts: %v", b.approved)
	}
	if err := dialogTester.Click("返回修改"); err != nil {
		t.Fatal(err)
	}
	dialogTester.Frame()
	if b.plan != nil || len(b.locals) != 2 {
		t.Fatalf("返回修改 did not return cleanly to upload selection: plan=%v locals=%v", b.plan, b.locals)
	}

	// Results map states to Chinese labels instead of raw English enums.
	b.results = []sshproxy.SFTPBatchResult{
		{State: sshproxy.BatchComplete, Item: sshproxy.SFTPBatchItem{Relative: "ok.txt"}},
		{State: sshproxy.BatchUnknown, Item: sshproxy.SFTPBatchItem{Relative: "unk.txt"}},
	}
	dialogTester.Frame()
	if !dialogTester.HasText("成功") || !dialogTester.HasText("状态未知") || dialogTester.HasText("complete") {
		t.Fatalf("expected localized batch results, got %v", dialogTester.Texts())
	}
}
