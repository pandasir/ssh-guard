package desktopui

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func newEditorTestApp(t *testing.T, dir string) (*App, *SessionTab) {
	t.Helper()
	app := newUnlockedTestApp(t)
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	server := newTestSSHServer(t, "fixture")
	server.sftpHandler = func(ch ssh.Channel) {
		instance, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(dir))
		if err == nil {
			_ = instance.Serve()
		}
	}
	app.dialConnFn = server.dial
	app.openAddHostModal()
	app.hostModal.name, app.hostModal.address = "editor-fixture", "127.0.0.1"
	app.hostModal.port, app.hostModal.username = "22", "ops"
	app.hostModal.authType, app.hostModal.password = store.AuthPassword, "fixture"
	app.saveHostForm()
	if app.hostOpen || len(app.hosts) != 1 {
		t.Fatal(app.hostModal.errMsg)
	}
	if err := app.store.UpsertKnownHost(&store.KnownHost{
		HostID: app.hosts[0].ID, KeyType: server.pubKey.Type(), Fingerprint: ssh.FingerprintSHA256(server.pubKey),
		PublicKeyBase64: base64.StdEncoding.EncodeToString(server.pubKey.Marshal()),
	}); err != nil {
		t.Fatal(err)
	}
	app.uiMu.Lock()
	app.connectHost(app.hosts[0].ID)
	pane := app.activeSessionTab()
	app.uiMu.Unlock()
	waitCond(t, 3*time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		return pane.status == "connected"
	}, "SFTP fixture connected")
	return app, pane
}

func TestSFTPEditorWorkspaceSaveAndDismiss(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture requires POSIX staging permissions")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "readme.txt")
	if err := os.WriteFile(target, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "picture.bin"), []byte{0, 1, 2}, 0o600); err != nil {
		t.Fatal(err)
	}
	app, pane := newEditorTestApp(t, dir)
	mounted := true
	tester := ui.NewTester(func(c *ui.Context) {
		if mounted {
			app.View(c)
		}
	}, 1280, 820)
	tester.Frame()
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
		tester.Frame()
	}
	waitFor := func(what string, ready func() bool) {
		t.Helper()
		waitCond(t, 3*time.Second, func() bool {
			app.uiMu.Lock()
			defer app.uiMu.Unlock()
			return ready()
		}, what)
		tester.Frame()
	}
	click("远程文件")
	waitFor("directory loaded", func() bool { return pane.remoteFiles != nil && len(pane.remoteFiles.list.Entries) == 2 })
	panel := pane.remoteFiles
	doubleClick := func(name string) {
		t.Helper()
		tester.Advance(600 * time.Millisecond)
		box, ok := tester.Find(name)
		if !ok {
			t.Fatalf("missing row %q", name)
		}
		x, y := box.X+4, box.Y+box.H/2
		tester.ClickAt(x, y)
		tester.ClickAt(x, y)
		tester.Frame()
	}
	doubleClick("picture.bin")
	waitFor("ineligible editor", func() bool { return panel.editor != nil && !panel.editor.loading })
	if !tester.HasText("下载文件") {
		t.Fatalf("fallback download not visible: %v", tester.Texts())
	}
	click("关闭编辑器")

	app.runUI(func() { app.handleTerminalOpenLink(pane.id, target) })
	waitFor("selected readme", func() bool { return panel.selectedName == "readme.txt" && !panel.busy })
	tester.Key(0, ui.KeySpace)
	waitFor("preview before editing", func() bool { return panel.preview != nil && panel.preview.content != nil })
	preview := panel.preview
	if err := os.WriteFile(target, []byte("modified after preview"), 0o644); err != nil {
		t.Fatal(err)
	}
	click("编辑")
	waitFor("text editor loaded", func() bool { return panel.editor != nil && panel.editor.revision != nil })
	editor := panel.editor
	if panel.preview != nil || preview.content.Len() != 0 || editor.content.Len() != len("modified after preview") {
		t.Fatal("editing failed to retire the preview and re-read the current file")
	}
	if !tester.Focused("文件内容") || app.terminalShouldAutoFocus(pane) || !tester.HasText("保存并替换") {
		t.Fatal("editor focus or save button missing")
	}
	app.uiMu.Lock()
	editor.content.Set("new fixture content")
	app.uiMu.Unlock()
	tester.Frame()
	if !tester.HasText("● 未保存") {
		t.Fatalf("expected dirty indicator after edit: %v", tester.Texts())
	}
	for _, size := range [][2]int{{960, 640}, {1280, 820}} {
		tester.SetSize(size[0], size[1])
		tester.Frame()
		if panel.editor != editor || editor.view.Buffer != editor.content || !editor.dirty() || !tester.Focused("文件内容") {
			t.Fatalf("resize to %v dropped or detached the unsaved editor", size)
		}
	}
	// A modal can keep its overlay identity through a simple resize. Also
	// exercise a full unmount before making the final edit through the view.
	mounted = false
	tester.Frame()
	mounted = true
	tester.Frame()
	if editor.view.Buffer != editor.content || !tester.Focused("文件内容") {
		t.Fatal("remount detached the visible draft from its save buffer")
	}
	editor.view.Buffer.Set("final edit after remount")
	tester.Frame()
	// Explicit close when dirty prompts for confirmation instead of silently discarding.
	click("关闭编辑器")
	if panel.editor == nil || !tester.HasText("有未保存修改，确认放弃吗？") {
		t.Fatalf("expected discard confirmation bar on dirty close: %v", tester.Texts())
	}
	click("继续编辑")
	if panel.editor == nil || editor.confirmDiscard {
		t.Fatal("继续编辑 should retain editor and clear discard prompt")
	}
	click("保存并替换")
	waitFor("editor saved and released", func() bool { return panel.editor == nil && !panel.busy })
	if data, err := os.ReadFile(target); err != nil || string(data) != "final edit after remount" || editor.content.Len() != 0 {
		t.Fatalf("save did not replace the expected file or release the editor: %q %v", data, err)
	}
	doubleClick("readme.txt")
	waitFor("editor reopened", func() bool { return panel.editor != nil && panel.editor.revision != nil })
	editor = panel.editor
	// Conflict triggers needsReopen and offers inline "重新加载".
	if err := os.WriteFile(target, []byte("externally modified"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.uiMu.Lock()
	editor.content.Set("local conflicting edit")
	app.uiMu.Unlock()
	tester.Frame()
	click("保存并替换")
	waitFor("remote conflict surfaced", func() bool { return panel.editor != nil && panel.editor.needsReopen })
	if !tester.HasText("重新加载") {
		t.Fatalf("expected 重新加载 button on remote conflict: %v", tester.Texts())
	}
	click("重新加载")
	waitFor("reloaded remote content", func() bool { return panel.editor != nil && panel.editor.revision != nil && !panel.editor.loading })
	var buf bytes.Buffer
	_, _ = panel.editor.content.WriteTo(&buf)
	if buf.String() != "externally modified" {
		t.Fatalf("reloaded content = %q, want externally modified", buf.String())
	}
	editor = panel.editor
	app.uiMu.Lock()
	app.addWorkspaceTab(&SessionTab{id: 300, kind: tabKindLocal, title: "local"})
	app.uiMu.Unlock()
	tester.Frame()
	if panel.editor != nil || editor.content.Len() != 0 || tester.HasText("保存并替换") {
		t.Fatal("switch left a stale editor")
	}
	app.uiMu.Lock()
	app.activatePane(pane)
	app.reconnectTab(pane)
	app.uiMu.Unlock()
	tester.Frame()
	if pane.remoteFiles != nil || strings.Contains(strings.Join(tester.Texts(), " "), "final edit after remount") {
		t.Fatal("reconnect retained an editor or its content")
	}
}
