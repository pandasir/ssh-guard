package desktopui

import (
	"io/fs"
	"slices"
	"strings"
	"testing"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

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
