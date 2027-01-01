package desktopui

import (
	"encoding/base64"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
	"github.com/pkg/sftp"
	sshfx "github.com/pkg/sftp/v2/encoding/ssh/filexfer"
	"golang.org/x/crypto/ssh"
)

func saveWorkspaceFrame(t *testing.T, view *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("SSH_GUARD_DUMP_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, view.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestRedesignedUIAndVisualRender(t *testing.T) {
	if got := formatHostEndpoint(store.Host{Username: "root", Address: "192.168.1.203", Port: 22}); got != "root@192.168.1.203" {
		t.Fatalf("expected port 22 omitted, got %q", got)
	}
	if got := formatHostEndpoint(store.Host{Username: "ops", Address: "10.0.0.5", Port: 2222}); got != "ops@10.0.0.5:2222" {
		t.Fatalf("expected non-default port included, got %q", got)
	}

	app, err := NewApp(Options{DataDir: t.TempDir(), SkipLoadVT: true})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	defer app.Shutdown()

	tt := ui.NewTester(app.View, 1280, 820)
	tt.SetScale(2)
	tt.Frame()

	saveWorkspaceFrame(t, tt, "unlock_view.png")

	app.unlockPass = "MasterPass!2026"
	app.unlockConfirm = "MasterPass!2026"
	app.submitUnlock()
	if !app.unlocked {
		t.Fatalf("unlock failed: %s", app.unlockErr)
	}

	tt.Frame()
	if !tt.HasText("添加主机") || !tt.HasText("导入 OpenSSH 配置") || tt.HasText("命令片段") {
		t.Fatalf("empty inventory actions: %v", tt.Texts())
	}
	saveWorkspaceFrame(t, tt, "workspace_initial.png")

	app.openAddHostModal()
	app.hostModal.name = "192.168.1.203"
	app.hostModal.username = "root"
	app.hostModal.address = "192.168.1.203"
	app.hostModal.port = "22"
	app.hostModal.authType = store.AuthPassword
	app.hostModal.password = "secret123"
	app.hostModal.guardEnabled = true
	app.saveHostForm()
	if app.hostModal.errMsg != "" {
		t.Fatalf("saveHostForm failed: %s", app.hostModal.errMsg)
	}
	if err := app.store.UpsertKnownHost(&store.KnownHost{
		HostID:          app.hosts[0].ID,
		KeyType:         "ssh-ed25519",
		Fingerprint:     "SHA256:DEMO",
		PublicKeyBase64: "AAAA",
	}); err != nil {
		t.Fatalf("UpsertKnownHost: %v", err)
	}
	if err := app.loadHosts(); err != nil {
		t.Fatalf("loadHosts: %v", err)
	}

	tt.Frame()

	for _, want := range []string{
		"会话", "主机", "192.168.1.203", "锁定", "连接主机", "本地终端", "命令面板",
	} {
		if !tt.HasText(want) {
			t.Fatalf("missing expected UI text %q in %q", want, tt.Texts())
		}
	}
	for _, forbidden := range []string{"NATIVE", "Ghostty", "待验证", "信封加密", "root@192.168.1.203", "未连接", "录像", "审计", "数据目录", "选择主机或打开本地终端"} {
		if tt.HasText(forbidden) {
			t.Fatalf("unexpected bloated UI text %q in %q", forbidden, tt.Texts())
		}
	}

	saveWorkspaceFrame(t, tt, "workspace_empty.png")
	if err := tt.Click("连接主机"); err != nil || !tt.Focused("搜索主机") {
		t.Fatalf("host search entry point: %v, %v", err, tt.Texts())
	}
	app.addWorkspaceTab(&SessionTab{id: 1, kind: tabKindSSH, host: app.hosts[0], status: "connecting"})
	tt.Frame()
	if tt.HasText("连接主机") || !tt.HasText("切换会话 192.168.1.203") {
		t.Fatalf("opening a session should switch views: %v", tt.Texts())
	}
	if err := tt.Click("关闭会话 1"); err != nil || len(app.tabs) != 0 || !tt.HasText("连接主机") {
		t.Fatalf("close final session: %v, %v", err, tt.Texts())
	}
}

// In-memory SFTP keeps the same POSIX paths on every platform, including Windows.
func TestWorkspaceRoundTrip(t *testing.T) {
	for _, lang := range []string{LangZhCN, LangEn} {
		for _, size := range [][2]int{{1280, 820}, {960, 640}} {
			name := fmt.Sprintf("%s-%s-%dx%d", runtime.GOOS, lang, size[0], size[1])
			t.Run(name, func(t *testing.T) {
				runWorkspaceRoundTrip(t, lang, name, size[0], size[1])
			})
		}
	}
}

func runWorkspaceRoundTrip(t *testing.T, lang, name string, width, height int) {
	const logPath = "/var/log/app/error.log"
	files := sftp.InMemHandler()
	for _, path := range []string{"/var", "/var/log", "/var/log/app", "/var/log/app/archive"} {
		if err := files.FileCmd.Filecmd(sftp.NewRequest("Mkdir", path)); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{logPath, "/var/log/app/access.log"} {
		req := sftp.NewRequest("Put", path)
		req.Flags = sshfx.FlagCreate | sshfx.FlagWrite
		out, err := files.FilePut.Filewrite(req)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := out.WriteAt([]byte("10:42:18  req=7f3\nupstream timeout\n\n10:42:21  req=8c1\nretry succeeded\n"), 0); err != nil {
			t.Fatal(err)
		}
	}
	const fixture = "workspace-fixture"
	server := newTestSSHServer(t, fixture)
	server.sftpHandler = func(ch ssh.Channel) { _ = sftp.NewRequestServer(ch, files).Serve() }
	app, err := NewApp(Options{DataDir: t.TempDir(), Language: lang, DialConn: server.dial})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.appMenu = app.buildAppMenu(runtime.GOOS)
	view := ui.NewTester(app.View, width, height)
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatalf("%v in %v", err, view.Texts())
		}
		view.Frame()
	}
	app.unlockPass, app.unlockConfirm = fixture, fixture
	click(app.tr("创建保险库", "Create Vault"))
	if !app.unlocked {
		t.Fatal(app.unlockErr)
	}
	app.hostLabels.kind = store.TagLabel
	app.hostLabels.name = "prod"
	app.saveHostLabel()
	if len(app.hostTags) != 1 {
		t.Fatal("missing environment tag")
	}
	app.openAddHostModal()
	app.hostModal.tagIDs = []int64{app.hostTags[0].ID}
	app.hostModal.name, app.hostModal.address = "prod-api-01", "192.0.2.10"
	app.hostModal.username, app.hostModal.authType, app.hostModal.password = "ops", store.AuthPassword, fixture
	app.saveHostForm()
	if len(app.hosts) != 1 {
		t.Fatal(app.hostModal.errMsg)
	}
	host := app.hosts[0]
	if err := app.store.UpsertKnownHost(&store.KnownHost{
		HostID: host.ID, KeyType: server.pubKey.Type(), Fingerprint: ssh.FingerprintSHA256(server.pubKey),
		PublicKeyBase64: base64.StdEncoding.EncodeToString(server.pubKey.Marshal()),
	}); err != nil {
		t.Fatal(err)
	}
	app.LockVault("")
	view.Frame()
	app.unlockPass = fixture
	click(app.tr("解锁", "Unlock"))
	if !app.unlocked {
		t.Fatal(app.unlockErr)
	}
	row, ok := view.Find(app.tr("选择主机 ", "Select host ") + host.Name)
	if !ok {
		t.Fatalf("host list: %v", view.Texts())
	}
	for range 2 {
		view.ClickAt(row.X+24, row.Y+row.H/2)
	}
	waitConnected := func(count int) {
		t.Helper()
		waitForDrawer(t, app, "connected panes", func() bool { return len(app.tabs) == count && app.activeSessionTab().status == "connected" })
		view.Frame()
	}
	waitConnected(1)
	first := app.activeSessionTab()
	app.appMenu.ItemByID(menuIDSplitRight).Click(nil, nil)
	waitConnected(2)
	click(app.tr("上下分屏", "Split Down"))
	waitConnected(3)
	app.runUI(func() { app.focusTerminalPane(first) })
	view.Frame()
	click(app.tr("上下分屏", "Split Down"))
	waitConnected(4)
	if app.appMenu.ItemByID(menuIDSplitRight).IsEnabled() {
		t.Fatal("pane limit")
	}
	// Each pane has its own shell. Display representative output before
	// switching back to the first pane to open the matching log entry.
	output := []string{
		logPath + ":42\r\n\r\n$ tail -n 2 error.log\r\n10:42:18  upstream timeout\r\n10:42:21  retry succeeded\r\n$ ",
		"$ ls /var/log/app\r\narchive  access.log  error.log\r\n$ ",
		"$ tail -f access.log\r\n10:42:18  GET /orders  502\r\n10:42:21  GET /orders  200",
		"$ uptime\r\n10:43  up 21 days,  2 users\r\n$ ",
	}
	for i, pane := range app.tabs {
		waitForDrawer(t, app, "shell output", func() bool { return strings.Contains(pane.term.Text(), "WELCOME-") })
		pane.term.Feed([]byte("\x1b[2J\x1b[H" + output[i]))
	}
	view.Frame()
	mod := ui.Ctrl | ui.Shift
	if app.isDarwin() {
		mod = ui.Super
	}
	view.Key(mod, ui.KeyK)
	view.Type(host.Name)
	view.Key(0, ui.KeyEnter)
	view.Frame()
	if app.commandPalette != nil || len(app.tabs) != 4 || app.activeSessionTab() != first || !view.Focused("Terminal") {
		t.Fatalf("palette selection: %v", view.Texts())
	}
	// Use the normal terminal path-click gesture.
	grid, ok := view.Find("Terminal")
	if !ok || app.hostEnvSeverity(first) != envProd {
		t.Fatal("missing production terminal")
	}
	// Hit the first line using this platform's actual terminal cell metrics.
	cols, rows := first.term.Size()
	if cols <= 0 || rows <= 0 {
		t.Fatalf("unmeasured terminal grid %dx%d", cols, rows)
	}
	cellW, cellH := (grid.W-12)/float32(cols), (grid.H-8)/float32(rows)
	view.ClickAtWith(ui.Cmd, grid.X+6+3.5*cellW, grid.Y+4+cellH/2)
	if first.remoteFiles == nil {
		t.Fatalf("file link in %v did not open a drawer (grid %dx%d)", grid, cols, rows)
	}
	waitForDrawer(t, app, "path selection", func() bool { return first.remoteFiles != nil && !first.remoteFiles.busy })
	panel := first.remoteFiles
	view.Frame()
	if panel.selectedName != "error.log" || !view.Focused(app.tr("文件列表", "File list")) {
		t.Fatalf("file selection=%q, list focus=%v, terminal focus=%v", panel.selectedName, panel.listFocused, view.Focused("Terminal"))
	}
	if width == 960 {
		view.Key(mod, ui.KeyB)
		if !app.sidebarOverlay || view.Focused("Terminal") {
			t.Fatal("overlay lost focus")
		}
		view.Key(0, ui.KeyEscape)
		view.Frame()
		if app.sidebarOverlay || !view.Focused(app.tr("文件列表", "File list")) {
			t.Fatalf("return from sidebar to files: %v", view.Texts())
		}
	}
	view.Key(0, ui.KeySpace)
	waitForDrawer(t, app, "preview", func() bool { return panel.preview != nil && !panel.preview.loading })
	view.Frame()
	if panel.preview.content == nil {
		t.Fatal(panel.preview.message)
	}
	saveWorkspaceFrame(t, view, name+"-preview.png")
	click(app.tr("编辑", "Edit"))
	waitForDrawer(t, app, "editor", func() bool { return panel.editor != nil && !panel.editor.loading })
	view.Frame()
	if !view.Focused(app.tr("文件内容", "File contents")) || app.appMenu.ItemByID(menuIDCloseTab).IsEnabled() {
		t.Fatal("editor focus or close guard")
	}
	click(app.tr("关闭编辑器", "Close Editor"))
	click(app.tr("关闭文件抽屉", "Close SFTP drawer"))
	if !view.Focused("Terminal") || app.activeSessionTab() != first || app.sidebarVisible() {
		t.Fatal("closing the drawer did not restore the focused pane and compact layout")
	}
	click(app.tr("锁定", "Lock"))
	if app.unlocked || len(app.tabs) != 0 || app.appMenu.ItemByID(menuIDCommandPalette).IsEnabled() {
		t.Fatal("stale session after lock")
	}
}
