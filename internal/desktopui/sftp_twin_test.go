package desktopui

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"ssh-guard/internal/sshproxy"
)

func TestSFTPTwinTransferRequiresVisibleSelection(t *testing.T) {
	app, tab, p := transferPanelFixture()
	p.twin = &twinPaneState{}
	left := &p.twin.left
	left.list = sshproxy.RemoteDirectory{Path: t.TempDir(), Entries: []fs.FileInfo{
		fakeFileInfo{name: ".hidden", mode: 0o600},
		fakeFileInfo{name: "hidden-by-filter", mode: 0o600},
		fakeFileInfo{name: "visible.txt", mode: 0o600},
	}}
	left.selectedName = "visible.txt"
	left.batchMode = true
	view := ui.NewTester(func(c *ui.Context) { app.twinCopyButton(c, tab, p, true, true) }, 320, 100)
	view.Frame()
	_ = view.Click("复制到右栏")
	if p.batch != nil || p.busy {
		t.Fatal("unchecked batch fell back to an old single selection")
	}
	left.filterQuery = "visible"
	left.batchSelected = map[string]bool{".hidden": true, "hidden-by-filter": true, "visible.txt": true}
	if names := left.transferNames(""); !slices.Equal(names, []string{"visible.txt"}) {
		t.Fatalf("hidden entries selected: %v", names)
	}
	if names := left.transferNames(".hidden"); len(names) != 0 {
		t.Fatalf("stale drag selected: %v", names)
	}
	left.batchMode = false
	left.selectedName = "hidden-by-filter"
	if names := left.transferNames(left.selectedName); len(names) != 0 {
		t.Fatalf("hidden single selection: %v", names)
	}
}

func TestSFTPTwinWorkspace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("SSH fixture requires POSIX paths")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	local, remote := filepath.Join(root, "local"), filepath.Join(root, "remote")
	for _, dir := range []string{local, remote} {
		if err := os.MkdirAll(filepath.Join(dir, "shared"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(local, "upload.txt"), []byte("upload"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remote, "download.txt"), []byte("download"), 0o600); err != nil {
		t.Fatal(err)
	}
	app, tab := newEditorTestApp(t, remote)
	app.platform = "darwin/arm64"
	view := ui.NewTester(app.View, 960, 640)
	view.Frame()
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
		view.Frame()
	}
	click("远程文件")
	waitForDrawer(t, app, "right directory", func() bool { return tab.remoteFiles != nil && !tab.remoteFiles.busy })
	view.Frame()
	p := tab.remoteFiles
	click("文件工作区")
	click("双栏文件管理")
	waitForDrawer(t, app, "left pane", func() bool { return p.twinVisible() && !p.twin.left.busy })
	view.Frame()
	click("输入左栏路径")
	if !view.Focused("左栏路径") {
		t.Fatal("left path did not take focus")
	}
	view.Key(ui.Super, ui.KeyA)
	view.Type(local)
	view.Key(0, ui.KeyEnter)
	waitForDrawer(t, app, "left path", func() bool { return !p.twin.left.busy })
	view.Frame()
	if p.twin.left.list.Path != local {
		t.Fatalf("unexpected local directory: %q (%q)", p.twin.left.pathDraft, p.twin.left.status)
	}
	left, hasLeft := view.Find("左栏文件列表")
	right, hasRight := view.Find("文件列表")
	if !hasLeft || !hasRight || left.W < 200 || right.W < 200 || left.X+left.W > right.X {
		t.Fatalf("left and right lists overlap: %v %v", left, right)
	}
	saveWorkspaceFrame(t, view, "sftp-twin.png")
	click("同步浏览")
	click("upload.txt")
	view.Key(0, ui.KeyUp)
	view.Key(0, ui.KeyEnter)
	waitForDrawer(t, app, "enter linked directory", func() bool { return !p.busy })
	if p.list.Path != filepath.Join(remote, "shared") || p.twin.left.list.Path != filepath.Join(local, "shared") {
		t.Fatalf("linked navigation failed: %s", p.status)
	}
	view.Frame()
	click("上一级")
	waitForDrawer(t, app, "linked parent", func() bool { return !p.busy })
	if p.list.Path != remote || p.twin.left.list.Path != local {
		t.Fatal("moving up in the right pane did not move the left pane")
	}
	if err := os.Mkdir(filepath.Join(remote, "missing"), 0o700); err != nil {
		t.Fatal(err)
	}
	app.runUI(func() { app.loadRemoteFiles(tab, p, filepath.Join(remote, "missing")) })
	waitForDrawer(t, app, "missing counterpart", func() bool { return !p.busy })
	if !p.failed || p.list.Path != remote || p.twin.left.list.Path != local {
		t.Fatal("a missing counterpart changed the linked locations")
	}
	view.Frame()
	drag := func(name, target, expected string) {
		t.Helper()
		item, visible := view.Find(name)
		area, found := view.Find(target)
		if !visible || !found {
			t.Fatalf("missing drag source %q or target %q", name, target)
		}
		x, y := item.X+8, item.Y+item.H/2
		toX, toY := area.X+area.W/2, area.Y+area.H/2
		view.Press(x, y)
		view.Move(x+10, y)
		view.Move(toX, toY)
		view.Release(toX, toY)
		view.Frame()
		waitForDrawer(t, app, "drop", func() bool { return !p.busy })
		view.Frame()
		if p.batch == nil || !p.batch.open || p.batch.plan == nil {
			t.Fatalf("drop %q did not open the review: %+v", name, p.batch)
		}
		click("开始传输")
		waitForDrawer(t, app, "complete transfer", func() bool { return !p.busy && !p.twin.left.busy })
		if len(p.batch.results) != 1 || p.batch.results[0].State != sshproxy.BatchComplete {
			t.Fatalf("unexpected transfer result: %+v", p.batch.results)
		}
		if _, err := os.Stat(filepath.Join(expected, name)); err != nil {
			t.Fatal(err)
		}
		view.Frame()
	}
	drag("upload.txt", "文件列表", remote)
	drag("download.txt", "左栏文件列表", local)
	click("双栏文件管理")
	if p.twinVisible() || !view.HasText("权限") {
		t.Fatal("closing dual pane did not restore file columns")
	}
}

func TestSFTPTwinConnectedPeer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("SSH fixture requires POSIX paths")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(root, "target")
	if err := os.Mkdir(destination, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "peer.txt"), []byte("relay"), 0o600); err != nil {
		t.Fatal(err)
	}
	app, peer := newEditorTestApp(t, root)
	app.lang = LangEn
	app.runUI(func() { app.connectHost(peer.host.ID) })
	tab := app.activeSessionTab()
	waitForDrawer(t, app, "second connection", func() bool { return tab != peer && tab.status == "connected" })
	app.runUI(func() { app.handleTerminalOpenLink(tab.id, destination) })
	p := tab.remoteFiles
	waitForDrawer(t, app, "second directory", func() bool { return p != nil && !p.busy })
	view := ui.NewTester(app.View, 1280, 820)
	view.Frame()
	clickNavigation(t, view, "File Workspace")
	clickNavigation(t, view, "Dual Pane")
	waitForDrawer(t, app, "local directory", func() bool { return p.twinVisible() && !p.twin.left.busy })
	view.Frame()
	clickNavigation(t, view, "Choose Left Location")
	if err := view.ChooseMenuItem(app.paneLabel(peer)); err != nil {
		t.Fatal(err)
	}
	waitForDrawer(t, app, "peer directory", func() bool { return p.twinVisible() && p.twin.peerID == peer.id && !p.twin.left.busy })
	view.Frame()
	clickNavigation(t, view, "peer.txt")
	if p.twin.left.selectedName != "peer.txt" {
		t.Fatalf("left selection after click: %q", p.twin.left.selectedName)
	}
	clickNavigation(t, view, "Copy to Right")
	waitForDrawer(t, app, "copy preview", func() bool { return !p.busy })
	view.Frame()
	if !view.HasText("Remote Copy") || p.batch == nil || p.batch.remoteCopy == nil || p.batch.plan == nil {
		t.Fatalf("remote copy preview unavailable: %v %+v", p.status, p.batch)
	}
	clickNavigation(t, view, "Start Transfer")
	waitForDrawer(t, app, "copy complete", func() bool { return !p.busy && p.batch.results != nil })
	if data, err := os.ReadFile(filepath.Join(destination, "peer.txt")); err != nil || string(data) != "relay" {
		t.Fatalf("peer file not copied: %v, %q", err, data)
	}
	app.runUI(func() {
		app.closeTabByID(peer.id)
		if _, ready := app.twinPeer(p.twin); ready {
			t.Fatal("disconnected session became a valid destination")
		}
	})
}

func TestSFTPTwinCounterpartSafety(t *testing.T) {
	root := t.TempDir()
	twin := &twinPaneState{leftRoot: root, rightRoot: "/remote"}
	for _, unsafe := range []string{"/remotely/item", "/remote/../outside", "/remote/name/./item", "/other"} {
		if _, ok := twin.counterpart(unsafe, false); ok {
			t.Fatalf("unsafe mapping accepted: %s", unsafe)
		}
	}
	if path, ok := twin.counterpart("/remote/dir/子目录", false); !ok || path != filepath.Join(root, "dir", "子目录") {
		t.Fatalf("incorrect local counterpart %q", path)
	}
	if runtime.GOOS == "windows" {
		t.Skip("symlink fixture requires POSIX")
	}
	link := filepath.Join(root, "outside")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	if _, err := readTwinDirectory(t.Context(), nil, link, root); err == nil {
		t.Fatal("linked browsing escaped its local root")
	}
}
