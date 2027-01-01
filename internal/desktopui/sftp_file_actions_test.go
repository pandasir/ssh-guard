package desktopui

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/pkg/sftp"
	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
	"golang.org/x/crypto/ssh"
)

func TestSFTPRecursiveDeleteCancellationKeepsPartialResult(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX paths")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(dir, "tree")
	if err := os.Mkdir(tree, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "entry"), []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := newTestSSHServer(t, "fixture")
	var replies atomic.Int32
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	server.sftpHandler = func(ch ssh.Channel) {
		instance, err := sftp.NewServer(&holdDataReply{ch, &replies, release, sshfx.PacketTypeStatus}, sftp.WithServerWorkingDirectory(dir))
		if err == nil {
			_ = instance.Serve()
		}
	}
	app, tab := connectedFixture(t, server)
	app.runUI(func() { app.toggleRemoteFiles(tab) })
	waitForDrawer(t, app, "initial listing", func() bool { return tab.remoteFiles != nil && !tab.remoteFiles.busy })
	panel := tab.remoteFiles
	if len(panel.list.Entries) != 1 {
		t.Fatalf("listing: %s", panel.status)
	}
	gen := panel.listGen
	// The first OK closes the enumerated directory. Hold the acknowledgement
	// of the first REMOVE until the user has confirmed cancellation.
	replies.Store(0)
	app.runUI(func() {
		app.openRemoteMutation(panel, panel.list.Entries[0], false)
		app.confirmRemoteMutation(tab, panel, panel.mutation)
	})
	waitForDrawer(t, app, "first removal", func() bool { return replies.Load() == 2 })
	app.runUI(func() { app.toggleRemoteFiles(tab) })
	view := ui.NewTester(app.View, 1080, 680)
	view.Frame()
	if !view.HasText("继续操作") || tab.remoteFiles != panel || panel.task == nil || panel.task.cancelled {
		t.Fatalf("close skipped mutation confirmation: %v", view.Texts())
	}
	clickNavigation(t, view, "取消并关闭")
	unblock()
	waitForDrawer(t, app, "partial delete refresh", func() bool { return !panel.busy && panel.task == nil })
	if tab.remoteFiles != panel || !panel.failed || panel.listGen == gen || !strings.Contains(panel.status, "已删除 1/2") {
		t.Fatalf("missing partial removal status: %q, gen %d", panel.status, panel.listGen)
	}
	if contents, err := os.ReadDir(tree); err != nil || len(contents) != 0 {
		t.Fatalf("unexpected remaining entries: %v, %v", contents, err)
	}
}

func TestSFTPFileActionsCreateCutPasteAndDelete(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX paths")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "dest")
	if err := os.Mkdir(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	app, tab := newEditorTestApp(t, dir)
	app.platform = "darwin/arm64"
	view := ui.NewTester(app.View, 1080, 680)
	view.Frame()
	click := func(label string) {
		t.Helper()
		clickNavigation(t, view, label)
		view.Frame()
	}
	choose := func(name, action string) {
		t.Helper()
		if err := view.RightClick(name); err != nil {
			t.Fatalf("right click %s: %v", name, err)
		}
		view.Frame()
		click(action)
	}
	waitListing := func(folder string, count int) {
		t.Helper()
		waitForDrawer(t, app, folder, func() bool {
			p := tab.remoteFiles
			return p != nil && !p.busy && p.list.Path == folder && len(p.list.Entries) == count
		})
		view.Frame()
	}
	click("远程文件")
	waitListing(dir, 1)
	p := tab.remoteFiles
	click("新建或粘贴")
	click("新建文件")
	view.Type("run.sh")
	click("创建")
	waitListing(dir, 2)
	click("run.sh")
	if !view.Focused("文件列表") || p.selectedName != "run.sh" {
		t.Fatalf("did not select file, focused=%v selection=%s", view.Focused("文件列表"), p.selectedName)
	}
	view.Key(ui.Super, ui.KeyX)
	view.Frame()
	if p.clipboard == nil || !p.clipboard.cut || p.clipboard.dir != dir {
		t.Fatalf("cut did not retain original selection: %+v", p.clipboard)
	}
	choose("dest", "打开目录")
	waitListing(dest, 0)
	click("粘贴")
	if p.mutation == nil || p.mutation.path != filepath.Join(dir, "run.sh") || p.mutation.target != dest {
		t.Fatalf("wrong move confirmation: %+v", p.mutation)
	}
	click("移动")
	waitListing(dest, 1)
	if p.clipboard != nil {
		t.Fatal("finished move left a pending cut")
	}
	choose("run.sh", "压缩…")
	view.Key(0, ui.KeyEnter)
	waitListing(dest, 2)
	choose("run.sh.zip", "解压到…")
	if p.mutation == nil || p.mutation.action != actionExtract || p.mutation.target != "run.sh (2)" {
		t.Fatal("extraction was not offered with a free destination")
	}
	view.Key(0, ui.KeyEnter)
	waitListing(dest, 3)
	view.Advance(5 * time.Second)
	choose("run.sh", "复制")
	app.runUI(func() { app.loadRemoteFiles(tab, p, dir) })
	waitListing(dir, 1)
	choose("dest", "粘贴到当前目录")
	waitForDrawer(t, app, "ready to copy", func() bool {
		return p.batch != nil && p.batch.plan != nil && !p.busy
	})
	view.Frame()
	click("开始传输")
	waitListing(dir, 2)
	if _, err := os.Stat(filepath.Join(dir, "run.sh")); err != nil {
		t.Fatalf("missing pasted file: %v", err)
	}
	choose("dest", "删除文件夹…")
	if !view.HasText("此操作将永久删除文件夹及其全部内容，不可撤销。") {
		t.Fatal("recursive delete did not show its scope")
	}
	click("确认删除")
	waitListing(dir, 1)
	if _, err := os.Stat(dest); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("directory still exists: %v", err)
	}
}
