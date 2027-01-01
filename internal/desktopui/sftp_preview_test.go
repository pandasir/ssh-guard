package desktopui

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func waitForDrawer(t *testing.T, app *App, name string, ready func() bool) {
	t.Helper()
	waitCond(t, 5*time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		return ready()
	}, name)
}

func TestSFTPPreviewKeyboardAndLayout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX paths")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "log.txt")
	if err := os.WriteFile(file, []byte("preview fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	app, tab := newEditorTestApp(t, dir)
	for _, width := range []int{1280, 1220, 1219, 960} {
		view := ui.NewTester(app.View, width, 640)
		view.Frame()
		key := func(k ui.Key) {
			view.Key(0, k)
			view.Frame()
		}
		app.runUI(func() { app.handleTerminalOpenLink(tab.id, file) })
		p := tab.remoteFiles
		waitForDrawer(t, app, "selection", func() bool { return !p.busy })
		view.Frame()
		before, ok := view.Find("Terminal")
		if !ok || !view.Focused("文件列表") || p.preview != nil {
			t.Fatal("opening path should only select the row")
		}
		otherWidth := 960
		if width < 1220 {
			otherWidth = 1280
		}
		view.SetSize(otherWidth, 640)
		view.SetSize(width, 640)
		if !view.Focused("文件列表") || p.selectedName != "log.txt" {
			t.Fatal("sidebar collapse lost the keyboard selection")
		}
		p.batchMode = true
		view.Frame()
		key(ui.KeySpace)
		if p.preview != nil {
			t.Fatal("batch selection opened preview")
		}
		p.batchMode = false
		view.Frame()
		key(ui.KeySpace)
		waitForDrawer(t, app, "preview", func() bool { return p.preview != nil && !p.preview.loading })
		view.Frame()
		preview := p.preview
		if !preview.view.ReadOnly || preview.content == nil || preview.content.Len() != len("preview fixture") {
			t.Fatalf("missing read-only buffer: %s", preview.message)
		}
		if _, visible := view.Find("文件列表"); visible != (width >= 1220) {
			t.Fatalf("width %d, directory visible %v", width, visible)
		}
		after, ok := view.Find("Terminal")
		if !ok || before.W != after.W || before.H != after.H {
			t.Fatalf("preview resized terminal from %v to %v", before, after)
		}
		view.ClickAt(after.X+10, after.Y+15)
		key(ui.KeySpace)
		key(ui.KeyEscape)
		if p.preview != preview || !view.Focused("Terminal") {
			t.Fatal("preview stole keys from the terminal")
		}
		box, ok := view.Find("文件预览")
		if !ok || box.H <= 0 {
			t.Fatal("missing preview content")
		}
		view.ClickAt(box.X+10, box.Y+10)
		view.SetSize(otherWidth, 640)
		view.SetSize(width, 640)
		if !p.keyboardFocused() || p.preview != preview || view.Focused("Terminal") {
			t.Fatal("resizing moved input away from preview")
		}
		key(ui.KeyEscape)
		if p.preview != nil || preview.content.Len() != 0 || p.selectedName != "log.txt" || !view.Focused("文件列表") {
			t.Fatal("escape did not return from preview to selection")
		}
		key(ui.KeySpace)
		waitForDrawer(t, app, "second preview", func() bool { return p.preview != nil && !p.preview.loading })
		view.Frame()
		key(ui.KeySpace)
		if p.preview != nil || !view.Focused("文件列表") {
			t.Fatal("space did not return from preview to list")
		}
		key(ui.KeyEscape)
		if tab.remoteFiles != nil || !view.Focused("Terminal") {
			t.Fatal("escape in idle list did not restore terminal focus")
		}
	}
}

func TestSFTPPreviewLimitsAndAudit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX paths")
	}
	dir := t.TempDir()
	app, pane := newEditorTestApp(t, dir)
	p := &remoteFilePanel{live: pane.conn.liveSession(), list: sshproxy.RemoteDirectory{Path: dir}}
	app.runUI(func() { pane.remoteFiles = p })
	for _, tc := range []struct {
		name  string
		data  string
		valid bool
	}{
		{"valid.txt", "remote file contents", true},
		{"empty.txt", "", true},
		{"binary.dat", string([]byte{0xff, 0}), false},
		{"oversize.txt", strings.Repeat("x", sshproxy.MaxRemoteTextBytes+1), false},
	} {
		target := filepath.Join(dir, tc.name)
		if err := os.WriteFile(target, []byte(tc.data), 0o600); err != nil {
			t.Fatal(err)
		}
		app.runUI(func() { app.toggleFilePreview(pane, p, fakeFileInfo{name: tc.name, mode: 0o600}) })
		waitForDrawer(t, app, tc.name, func() bool { return p.preview != nil && !p.preview.loading })
		if (p.preview.content != nil) != tc.valid || (p.preview.message == "") != tc.valid {
			t.Fatalf("unexpected preview outcome %s: %s", tc.name, p.preview.message)
		}
		app.runUI(func() { p.closePreview() })
	}
	for _, mode := range []fs.FileMode{fs.ModeSymlink, fs.ModeNamedPipe, fs.ModeDir} {
		app.runUI(func() { app.toggleFilePreview(pane, p, fakeFileInfo{name: "valid.txt", mode: mode}) })
		if p.preview != nil {
			t.Fatalf("preview allowed special mode %s", mode)
		}
	}
	logs, err := app.store.ListAuditLogs(100)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool)
	for _, l := range logs {
		if l.EventType == "SFTP_DOWNLOAD" {
			if seen[l.RemotePath] || strings.Contains(l.Detail, "remote file contents") || l.SessionID != p.live.SessionID() {
				t.Fatal("duplicate, unsafe or misattributed download audit")
			}
			seen[l.RemotePath] = true
		}
	}
	if len(seen) != 4 {
		t.Fatalf("got %d download records", len(seen))
	}
	jump := pane.host
	jump.ID, jump.Name, jump.Address = 0, "internal", "internal.test"
	jump.RouteMode, jump.JumpIDs, jump.PTYJumpConfig = store.RoutePTYJump, []int64{pane.host.ID}, "{}"
	live, err := sshproxy.DialSession(t.Context(), sshproxy.BridgeConfig{Store: app.store, Vault: app.vault, Host: &jump, DialConn: app.dialConnFn})
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	other := &SessionTab{id: 400, kind: tabKindSSH, status: "connected", conn: newTabConn(nil), host: jump}
	other.conn.live = live
	other.remoteFiles = &remoteFilePanel{live: live, list: p.list}
	app.runUI(func() {
		app.addWorkspaceTab(other)
		app.toggleFilePreview(other, other.remoteFiles, fakeFileInfo{name: "valid.txt", mode: 0o600})
	})
	if !live.IsPTYJump() || other.remoteFiles.preview != nil {
		t.Fatal("interactive jump exposed bastion file")
	}
	// Saved PTY profiles may use the original bastion operations, but cannot
	// present destructive target actions for a shell reached inside that PTY.
	files := other.remoteFiles
	entry := fakeFileInfo{name: "valid.txt", mode: 0o600}
	app.rememberRemoteEntry(files, entry, true)
	app.openFileAction(files, actionNewFile, files.list.Path, nil)
	app.openFileAction(files, actionCompress, files.list.Path, entry)
	app.openRemoteMutation(files, fakeFileInfo{name: "tree", mode: fs.ModeDir | 0o700}, false)
	app.selectTwinPeer(other, files, nil)
	if files.clipboard != nil || files.mutation != nil || files.twin != nil {
		t.Fatal("PTY route exposed target-only operations")
	}
	app.openRemoteMutation(files, entry, false)
	view := ui.NewTester(func(c *ui.Context) { app.renderRemoteMutation(c, other, files) }, 720, 520)
	view.Frame()
	if !view.HasText("跳板机 127.0.0.1:22:" + filepath.Join(files.list.Path, entry.Name())) {
		t.Fatalf("confirmation did not identify the actual bastion: %v", view.Texts())
	}
}

func TestSFTPPreviewDropsQueuedContent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX paths")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sample"), []byte("queued text"), 0o600); err != nil {
		t.Fatal(err)
	}
	app, pane := newEditorTestApp(t, dir)
	p := &remoteFilePanel{live: pane.conn.liveSession(), list: sshproxy.RemoteDirectory{Path: dir}}
	entry := fakeFileInfo{name: "sample", mode: 0o600}
	app.runUI(func() {
		pane.remoteFiles = p
		app.splitTerminalPane(pane, pane.host.ID, false)
	})
	other := app.activeSessionTab()
	waitForDrawer(t, app, "sibling", func() bool { return other.status == "connected" })
	app.runUI(func() {
		app.activatePane(pane)
		app.toggleFilePreview(pane, p, entry)
		preview := p.preview
		// Hold UI dispatch while the I/O worker hands off plaintext.
		waitCond(t, 3*time.Second, func() bool {
			preview.mu.Lock()
			defer preview.mu.Unlock()
			return len(preview.pending) != 0
		}, "queued preview")
		pending := preview.pending
		app.activatePane(other)
		app.activatePane(pane)
		if p.preview != nil || len(preview.pending) != 0 || string(pending) != strings.Repeat("\x00", len(pending)) {
			t.Fatal("queued text survived switch to same host")
		}
		app.toggleFilePreview(pane, p, entry)
	})
	waitForDrawer(t, app, "reopened preview", func() bool { return p.preview != nil && p.preview.content != nil })
	loaded := p.preview
	app.runUI(func() { app.LockVault("test") })
	if p.preview != nil || loaded.content.Len() != 0 || loaded.ctx.Err() == nil {
		t.Fatal("loaded preview survived lock")
	}
}
