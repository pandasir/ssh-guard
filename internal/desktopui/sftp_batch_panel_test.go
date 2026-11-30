package desktopui

import (
	"slices"
	"strings"
	"testing"

	"ssh-guard/internal/sshproxy"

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
