package desktopui

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSFTPFileWorkspaceSessionFocus(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX paths")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "data.txt"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	app, first := newEditorTestApp(t, dir)
	app.platform = "darwin/arm64"
	view := ui.NewTester(app.View, 1280, 820)
	openFiles := func(tab *SessionTab) {
		t.Helper()
		view.Frame()
		clickNavigation(t, view, "远程文件")
		waitForDrawer(t, app, "directory", func() bool {
			return tab.remoteFiles != nil && !tab.remoteFiles.busy && len(tab.remoteFiles.list.Entries) == 1
		})
		view.Frame()
	}
	openFiles(first)
	clickNavigation(t, view, "文件工作区")
	app.runUI(func() { app.connectHost(first.host.ID) })
	second := app.activeSessionTab()
	waitForDrawer(t, app, "second session", func() bool { return second != first && second.status == "connected" })
	openFiles(second)
	clickNavigation(t, view, "过滤当前目录")
	view.Type("data")
	if !second.remoteFiles.filterFocused || second.remoteFiles.filterQuery != "data" {
		t.Fatal("directory filter did not receive input")
	}
	view.Key(ui.Super, ui.Key1)
	if app.activeSessionTab() != first || !view.Focused("Terminal") || first.remoteFiles.filterFocused || first.remoteFiles.filterQuery != "" {
		t.Fatal("directory filter captured input in another session")
	}
	clickNavigation(t, view, "data.txt")
	if !view.Focused("文件列表") {
		t.Fatal("file selection did not focus the list")
	}
	view.Key(ui.Super, ui.Key2)
	if app.activeSessionTab() != second || !view.Focused("Terminal") || second.remoteFiles.keyboardFocused() || second.remoteFiles.filterQuery != "data" {
		t.Fatal("session switch shared focus or reset the saved directory filter")
	}
}

func TestSFTPFileWorkspaceTransfer(t *testing.T) {
	app, tab, panel := transferPanelFixture()
	app.lang = LangEn
	var cancelled bool
	task := panel.beginTransferTask(func() { cancelled = true }, false)
	panel.transfer = &activeTransfer{fileName: "a.txt", copied: 8, total: 10}
	view := ui.NewTester(app.renderWorkspace, 960, 640)
	for _, size := range []struct {
		window int
		drawer float32
	}{{1280, 340}, {960, defaultFileWidth}, {960, 280}} {
		view.SetSize(size.window, 640)
		app.fileWidth = size.drawer
		view.Frame()
		if app.effectiveFileWidth() != size.drawer {
			t.Fatalf("expected drawer width %v, got %v", size.drawer, app.effectiveFileWidth())
		}
		for _, label := range []string{"Upload", "Batch", "File Workspace", "Close SFTP drawer"} {
			button, ok := view.Find(label)
			if !ok || button.W < 26 || button.X+button.W > float32(size.window) {
				t.Fatalf("%s clipped at drawer width %v: %v", label, size.drawer, button)
			}
		}
	}
	if err := view.Click("File Workspace"); err != nil {
		t.Fatal(err)
	}
	if !app.fileWorkspace || panel.task != task || !view.HasText("80%") {
		t.Fatal("switching layouts lost transfer progress")
	}
	if err := view.Click("Close SFTP drawer"); err != nil {
		t.Fatal(err)
	}
	if !panel.confirmingClose() || cancelled || !app.fileWorkspace || tab.remoteFiles != panel {
		t.Fatal("workspace closed or cancelled an active transfer without confirmation")
	}
	if err := view.Click("Continue Transfer"); err != nil {
		t.Fatal(err)
	}
	if panel.confirmingClose() || cancelled || !app.fileWorkspace || panel.task != task {
		t.Fatal("keeping a transfer did not preserve the workspace")
	}
}

func TestSFTPFileWorkspace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX paths")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "compose.yaml")
	if err := os.WriteFile(target, []byte("services:\n  api:\n    image: api:2.8.4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "version.txt"), []byte("2.8.4"), 0o600); err != nil {
		t.Fatal(err)
	}
	app, tab := newEditorTestApp(t, dir)
	view := ui.NewTester(app.View, 1280, 820)
	view.Frame()
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
		view.Frame()
	}
	app.runUI(func() { app.handleTerminalOpenLink(tab.id, target) })
	panel := tab.remoteFiles
	waitForDrawer(t, app, "selected file", func() bool { return panel != nil && !panel.busy })
	view.Frame()
	drawerWidth, hidden := app.fileWidth, app.sidebarHidden
	click("文件工作区")
	if !app.fileWorkspace || app.fileFocus || panel.preview != nil || panel.selectedName != "compose.yaml" {
		t.Fatal("entering the workspace should retain the selection without reading the file")
	}
	for _, label := range []string{"名称", "大小", "权限", "修改时间", "-rw-------", "5 B"} {
		if !view.HasText(label) {
			t.Fatalf("missing workspace column %q in %v", label, view.Texts())
		}
	}
	click("按大小排序")
	if panel.visibleEntries()[0].Name() != "version.txt" || panel.sortDesc {
		t.Fatal("column did not sort by ascending size")
	}
	click("按大小排序")
	if panel.visibleEntries()[0].Name() != "compose.yaml" || !panel.sortDesc {
		t.Fatal("repeated column click did not reverse sort order")
	}
	click("预览所选文件")
	waitForDrawer(t, app, "workspace preview", func() bool { return panel.preview != nil && !panel.preview.loading })
	preview := panel.preview
	for _, size := range [][2]int{{1280, 820}, {960, 640}} {
		view.SetSize(size[0], size[1])
		view.Frame()
		list, listOK := view.Find("文件列表")
		text, textOK := view.Find("文件预览")
		term, termOK := view.Find("Terminal")
		if !listOK || !textOK || !termOK || list.X+list.W > text.X || list.Y+list.H > term.Y || text.Y+text.H > term.Y || term.H < 120 {
			t.Fatalf("workspace at %v: list=%v preview=%v terminal=%v", size, list, text, term)
		}
	}
	saveWorkspaceFrame(t, view, "file-workspace.png")
	before, _ := view.Find("Terminal")
	view.Press(440, before.Y-1)
	view.Move(440, before.Y-41)
	view.Release(440, before.Y-41)
	view.Frame()
	after, _ := view.Find("Terminal")
	if after.H <= before.H+20 || panel.preview != preview {
		t.Fatalf("dragging the file divider did not resize the same session: %v -> %v", before, after)
	}
	click("返回文件栏")
	if app.fileWorkspace || panel.preview != preview || app.fileWidth != drawerWidth || app.sidebarHidden != hidden || !view.HasText("SFTP") {
		t.Fatal("restoring the drawer lost its state or preview")
	}
	click("文件工作区")
	click("关闭文件抽屉")
	if app.fileWorkspace || tab.remoteFiles != nil || preview.content.Len() != 0 || !view.Focused("Terminal") {
		t.Fatal("closing the workspace did not retire the preview and restore focus")
	}
}
