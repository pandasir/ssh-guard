package desktopui

import (
	"context"
	"encoding/base64"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/ssh"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

func TestSFTPPickerRejectsStaleDestination(t *testing.T) {
	for _, reason := range []string{"directory changed", "connection changed", "vault locked"} {
		t.Run(reason, func(t *testing.T) {
			live := new(sshproxy.LiveSession)
			panel := &remoteFilePanel{live: live, list: sshproxy.RemoteDirectory{Path: "/original"}, busy: true}
			tab := &SessionTab{id: 1, kind: tabKindSSH, status: "connected", conn: &TabConn{live: live}, remoteFiles: panel}
			other := &SessionTab{id: 2, kind: tabKindSSH, status: "connected"}
			app := &App{unlocked: true, tabs: []*SessionTab{tab, other}, activeTab: 1}
			switch reason {
			case "directory changed":
				panel.list.Path = "/different"
			case "connection changed":
				tab.conn.live = new(sshproxy.LiveSession)
			case "vault locked":
				app.unlocked = false
			}
			app.finishTransferPicker(tab, panel, "/original", fileTransfer{
				upload: true, local: "/local/example", remote: "/original/example",
			}, nil)
			if panel.cancel != nil || panel.pending != nil {
				t.Fatal("stale picker started or queued a transfer")
			}
			if app.unlocked && !strings.Contains(panel.status, "原会话或目录已变更") {
				t.Fatalf("missing stale-selection explanation: %q", panel.status)
			}
		})
	}
}

func TestSFTPPanelRendersWithTerminalTabs(t *testing.T) {
	live := new(sshproxy.LiveSession)
	sshTab := &SessionTab{
		id: 1, kind: tabKindSSH, status: "connected", conn: &TabConn{live: live},
		host:        store.Host{Name: "prod-web"},
		remoteFiles: &remoteFilePanel{live: live, homeDir: "/example", list: sshproxy.RemoteDirectory{Path: "/example"}},
	}
	localTab := &SessionTab{id: 2, kind: tabKindLocal, status: "connected"}
	app := &App{unlocked: true, tabs: []*SessionTab{sshTab, localTab}}
	tester := ui.NewTester(app.renderWorkspace, 1180, 760)
	tester.Frame()
	if !tester.HasText("example") || !tester.HasText("上传") || !tester.HasText("SFTP") {
		t.Fatalf("missing connected file drawer: %v", tester.Texts())
	}
	if tester.HasText("SFTP · prod-web") {
		t.Fatalf("drawer header duplicated host name: %v", tester.Texts())
	}
	if app.effectiveFileWidth() != defaultFileWidth {
		t.Fatalf("file width = %v, want %v", app.effectiveFileWidth(), defaultFileWidth)
	}
	if !app.terminalShouldAutoFocus(sshTab) {
		t.Fatal("terminal should auto-focus when no drawer input or modal is active")
	}
	sshTab.remoteFiles.editingPath = true
	if app.terminalShouldAutoFocus(sshTab) {
		t.Fatal("terminal should not auto-focus while editing SFTP path")
	}
	sshTab.remoteFiles.editingPath = false

	app.activeTab = 1
	tester.Frame()
	if tester.HasText("example") || tester.HasText("SFTP") || tester.HasText("远程文件") {
		t.Fatalf("local tab exposed SSH file actions: %v", tester.Texts())
	}
	app.activeTab = 0
	app.appMenu = app.buildAppMenu("darwin")
	app.platform = "darwin/arm64"
	view := ui.NewTester(app.View, 1280, 820)
	check := func(width int, sidebar bool, files float32) {
		t.Helper()
		view.SetSize(width, 640)
		view.Frame()
		_, shown := view.Find("侧边栏")
		if shown != sidebar || app.appMenu.ItemByID(menuIDToggleSidebar).IsChecked() != sidebar || app.effectiveFileWidth() != files {
			t.Fatalf("layout at %d: sidebar=%v, width=%v, expected %v/%v", width, shown, app.effectiveFileWidth(), sidebar, files)
		}
		if files > 0 {
			box, ok := view.Find("SFTP")
			if !ok || box.X < float32(width)-files || box.X > float32(width)-files+20 {
				t.Fatalf("drawer at %d: heading at %v, width %v", width, box, files)
			}
		}
	}
	check(1280, true, 320)
	check(1220, true, 320)
	check(1219, false, 320)
	check(960, false, 320)
	if app.sidebarHidden {
		t.Fatal("automatic layout changed saved visibility")
	}
	view.Key(ui.Super, ui.KeyB)
	check(960, true, 320)
	view.Key(0, ui.KeyEscape)
	check(960, false, 320)
	check(1280, true, 320)
	view.Press(959, 400)
	view.Move(923, 400)
	view.Release(923, 400)
	check(1280, true, 356)
	if err := view.Click("文件栏布局"); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem("文件专注"); err != nil {
		t.Fatal(err)
	}
	check(1280, false, (1280-workspaceRailWidth)/2)
	check(1920, false, (1920-workspaceRailWidth)/2)
	app.toggleFileFocus()
	check(1280, true, 356)
	view.Advance(time.Second)
	view.ClickAt(923, 400)
	view.ClickAt(923, 400)
	check(1280, true, 320)
	app.sidebarWidth = 282
	check(1220, false, 320)
	check(1290, true, 320)
	check(960, false, 320)
	app.toggleSidebar()
	app.toggleSidebar()
	app.activeTab = 1
	check(1280, false, 0)
	if !app.sidebarHidden {
		t.Fatal("manual hide was lost after switching to a local terminal")
	}
}

func TestSFTPVaultLockSharesCleanupDeadline(t *testing.T) {
	server := newTestSSHServer(t, "password")
	server.sftpRequests = make(chan struct{}, 2)
	app, err := NewApp(Options{DataDir: t.TempDir(), DialConn: server.dial, SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.unlockPass, app.unlockConfirm = "TestMasterPassword", "TestMasterPassword"
	app.submitUnlock()
	if !app.unlocked {
		t.Fatal(app.unlockErr)
	}
	app.openAddHostModal()
	app.hostModal.name = "sftp-stalled"
	app.hostModal.username = "user"
	app.hostModal.address = "127.0.0.1"
	app.hostModal.port = "22"
	app.hostModal.authType = store.AuthPassword
	app.hostModal.password = "password"
	app.saveHostForm()
	if len(app.hosts) != 1 {
		t.Fatalf("save host: %s", app.hostModal.errMsg)
	}
	host, err := app.store.GetHost(app.hosts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.store.UpsertKnownHost(&store.KnownHost{
		HostID: host.ID, KeyType: server.pubKey.Type(), Fingerprint: ssh.FingerprintSHA256(server.pubKey),
		PublicKeyBase64: base64.StdEncoding.EncodeToString(server.pubKey.Marshal()),
	}); err != nil {
		t.Fatal(err)
	}

	result := make(chan error, 2)
	var confirmations []*sftpTransferTask
	for i := 0; i < 2; i++ {
		live, err := sshproxy.DialSession(context.Background(), sshproxy.BridgeConfig{
			Store: app.store, Vault: app.vault, Host: host, DialConn: server.dial,
		})
		if err != nil {
			t.Fatal(err)
		}
		conn := newTabConn(nil)
		conn.live = live
		panel := &remoteFilePanel{live: live}
		pane := &SessionTab{id: i + 1, kind: tabKindSSH, status: "connected", conn: conn, remoteFiles: panel}
		app.tabs = append(app.tabs, pane)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		confirmations = append(confirmations, panel.beginTransferTask(cancel, true))
		app.requestDrawerClose(pane, panel)
		defer live.Close()
		go func() { _, err := live.ListRemoteFiles(ctx, ""); result <- err }()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-server.sftpRequests:
		case <-time.After(3 * time.Second):
			t.Fatal("SFTP requests did not reach the server")
		}
	}
	started := time.Now()
	app.LockVault("test shared cleanup budget")
	if elapsed := time.Since(started); elapsed > sshproxy.SFTPCleanupBudget+1500*time.Millisecond {
		t.Fatalf("lock took %s", elapsed)
	}
	if app.unlocked || app.vault.IsUnlocked() || len(app.tabs) != 0 {
		t.Fatal("vault and SSH tabs were not cleared")
	}
	for _, task := range confirmations {
		if task.confirmClose || !task.cancelled {
			t.Fatal("lock did not invalidate pending close confirmation")
		}
	}
	for i := 0; i < 2; i++ {
		select {
		case err := <-result:
			if err == nil {
				t.Fatal("cancelled listing succeeded")
			}
		case <-time.After(time.Second):
			t.Fatal("closing SSH transports did not interrupt SFTP")
		}
	}
}

type fakeFileInfo struct {
	name    string
	size    int64
	mode    fs.FileMode
	modTime time.Time
}

func (f fakeFileInfo) Name() string       { return f.name }
func (f fakeFileInfo) Size() int64        { return f.size }
func (f fakeFileInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeFileInfo) ModTime() time.Time { return f.modTime }
func (f fakeFileInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeFileInfo) Sys() any           { return nil }

func TestSFTPPathBreadcrumbsAndDirectEdit(t *testing.T) {
	segs := posixPathSegments("/var/log/nginx")
	if len(segs) != 4 || segs[0].fullPath != "/" || segs[1].fullPath != "/var" || segs[2].fullPath != "/var/log" || segs[3].fullPath != "/var/log/nginx" {
		t.Fatalf("unexpected breadcrumbs: %+v", segs)
	}
	if root := posixPathSegments("/"); len(root) != 1 || root[0].fullPath != "/" {
		t.Fatalf("unexpected root breadcrumbs: %+v", root)
	}

	live := new(sshproxy.LiveSession)
	panel := &remoteFilePanel{
		live:    live,
		homeDir: "/home/deploy",
		list:    sshproxy.RemoteDirectory{Path: "/var/log/nginx"},
	}
	tab := &SessionTab{id: 1, kind: tabKindSSH, status: "connected", conn: &TabConn{live: live}, host: store.Host{Name: "web"}, remoteFiles: panel}
	app := &App{unlocked: true, tabs: []*SessionTab{tab}}
	tester := ui.NewTester(app.renderWorkspace, 1180, 760)
	tester.Frame()
	for _, want := range []string{"/", "log", "nginx", "编辑路径", "回到初始目录 (~)", "输入路径直达", "跟随终端目录"} {
		if !tester.HasText(want) {
			t.Fatalf("expected %q in path bar, got %v", want, tester.Texts())
		}
	}
	if tester.HasText("拖入单文件上传") {
		t.Fatalf("unexpected static footer bloat in %v", tester.Texts())
	}

	// Switching to edit mode renders the direct path input and disables terminal auto-focus.
	panel.editingPath = true
	panel.pathDraft = "/etc/nginx"
	tester.Frame()
	if !tester.HasText("取消") {
		t.Fatalf("expected cancel button in path edit mode: %v", tester.Texts())
	}
	if app.terminalShouldAutoFocus(tab) {
		t.Fatal("terminal should not steal focus during path edit")
	}
}

func TestSFTPFilterHiddenSortAndVirtualList(t *testing.T) {
	if got := formatByteSize(0); got != "0 B" {
		t.Fatalf("formatByteSize(0) = %q", got)
	}
	if got := formatByteSize(1536); got != "1.5 KB" {
		t.Fatalf("formatByteSize(1536) = %q", got)
	}
	if got := formatByteSize(2 * 1024 * 1024); got != "2.0 MB" {
		t.Fatalf("formatByteSize(2MB) = %q", got)
	}

	base := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	entries := []fs.FileInfo{
		fakeFileInfo{name: ".env", size: 64, mode: 0o600, modTime: base},
		fakeFileInfo{name: "zeta.log", size: 100, mode: 0o644, modTime: base.Add(2 * time.Hour)},
		fakeFileInfo{name: "alpha.txt", size: 5000, mode: 0o644, modTime: base.Add(1 * time.Hour)},
		fakeFileInfo{name: "subdir", mode: fs.ModeDir | 0o755, modTime: base},
	}
	for i := 0; i < 60; i++ {
		entries = append(entries, fakeFileInfo{name: fmt.Sprintf("item-%02d.dat", i), size: int64(i * 10), mode: 0o644, modTime: base})
	}

	panel := &remoteFilePanel{
		live: new(sshproxy.LiveSession),
		list: sshproxy.RemoteDirectory{Path: "/srv", Entries: entries},
	}

	// Hidden files are excluded by default; directories are pinned first.
	vis := panel.visibleEntries()
	if len(vis) != len(entries)-1 {
		t.Fatalf("visible count without hidden = %d, want %d", len(vis), len(entries)-1)
	}
	if vis[0].Name() != "subdir" {
		t.Fatalf("first entry = %q, want subdir pinned first", vis[0].Name())
	}

	// Enable hidden files and filter.
	panel.showHidden = true
	panel.filterQuery = ".env"
	vis = panel.visibleEntries()
	if len(vis) != 1 || vis[0].Name() != ".env" {
		t.Fatalf("expected .env after enabling hidden + filter, got %v", vis)
	}

	// Sort by size descending: directory still stays pinned first, then largest regular file.
	panel.filterQuery = ""
	panel.sortBy = sftpSortSize
	panel.sortDesc = true
	vis = panel.visibleEntries()
	if vis[0].Name() != "subdir" || vis[1].Name() != "alpha.txt" {
		t.Fatalf("size-desc sort with dir first failed: [0]=%q [1]=%q", vis[0].Name(), vis[1].Name())
	}

	// Render >50 entries without any manual pagination buttons.
	tab := &SessionTab{id: 1, kind: tabKindSSH, status: "connected", conn: &TabConn{live: panel.live}, host: store.Host{Name: "srv"}, remoteFiles: panel}
	app := &App{unlocked: true, tabs: []*SessionTab{tab}}
	tester := ui.NewTester(app.renderWorkspace, 1180, 760)
	tester.Frame()
	if tester.HasText("上一页") || tester.HasText("下一页") {
		t.Fatal("manual pagination buttons should not be rendered with virtualized list")
	}
}

func TestSFTPRowInteractionsAndNonRegularEntries(t *testing.T) {
	live := new(sshproxy.LiveSession)
	panel := &remoteFilePanel{
		live:         live,
		selectedName: "current",
		list: sshproxy.RemoteDirectory{
			Path: "/opt/app",
			Entries: []fs.FileInfo{
				fakeFileInfo{name: "releases", mode: fs.ModeDir | 0o755},
				fakeFileInfo{name: "current", mode: fs.ModeSymlink | 0o777},
				fakeFileInfo{name: "config.yaml", size: 2048, mode: 0o644},
			},
		},
	}
	tab := &SessionTab{id: 1, kind: tabKindSSH, status: "connected", conn: &TabConn{live: live}, host: store.Host{Name: "app"}, remoteFiles: panel}
	app := &App{unlocked: true, tabs: []*SessionTab{tab}}
	tester := ui.NewTester(app.renderWorkspace, 1180, 760)
	tester.Frame()

	// Selected symlink exposes copy-path and rename, but never download.
	if tester.HasText("下载 current") {
		t.Fatal("symlink row should not expose download action")
	}
	if !tester.HasText("复制路径 current") {
		t.Fatalf("symlink row should expose copy-path action: %v", tester.Texts())
	}

	// Selecting a regular file exposes download, rename, and copy-path.
	panel.selectedName = "config.yaml"
	tester.Frame()
	if !tester.HasText("下载 config.yaml") || !tester.HasText("重命名 config.yaml") || !tester.HasText("复制路径 config.yaml") {
		t.Fatalf("regular file row missing expected actions: %v", tester.Texts())
	}
}

func TestSFTPOverwriteOnlyModalConfirmation(t *testing.T) {
	live := new(sshproxy.LiveSession)
	panel := &remoteFilePanel{
		live: live,
		list: sshproxy.RemoteDirectory{Path: "/srv/data"},
	}
	tab := &SessionTab{id: 1, kind: tabKindSSH, status: "connected", conn: &TabConn{live: live}, host: store.Host{Name: "db1"}, remoteFiles: panel}
	app := &App{unlocked: true, tabs: []*SessionTab{tab}}

	// Case 1: Existing remote target opens overwrite modal and does NOT start transfer yet.
	tr := fileTransfer{upload: true, local: "/tmp/dump.sql", remote: "/srv/data/dump.sql"}
	app.finishPreflightResult(tab, panel, false, tr, true, nil)
	if panel.pending == nil || !panel.pendingOpen || !panel.pending.overwrite {
		t.Fatal("expected overwrite confirmation modal for existing destination")
	}
	if panel.transfer != nil {
		t.Fatal("transfer must not start before overwrite confirmation")
	}

	tester := ui.NewTester(app.renderWorkspace, 1180, 760)
	tester.Frame()
	if !tester.HasText("覆盖远程文件？") || !tester.HasText("db1:/srv/data/dump.sql") || !tester.HasText("确认覆盖") {
		t.Fatalf("overwrite modal missing expected details: %v", tester.Texts())
	}

	// Cancel modal clears pending state without starting transfer.
	panel.pending = nil
	panel.pendingOpen = false

	// Case 2: Non-existent remote target skips confirmation modal and begins transfer immediately.
	trNew := fileTransfer{upload: true, local: "/tmp/new.sql", remote: "/srv/data/new.sql"}
	live.CancelSFTP()
	app.uiMu.Lock()
	app.finishPreflightResult(tab, panel, false, trNew, false, nil)
	gotPending := panel.pending
	gotPendingOpen := panel.pendingOpen
	gotTransfer := panel.transfer
	app.uiMu.Unlock()
	if gotPending != nil || gotPendingOpen {
		t.Fatal("non-existent upload target should not open confirmation modal")
	}
	if gotTransfer == nil || gotTransfer.fileName != "new.sql" {
		t.Fatalf("expected non-existent upload to start immediately, got transfer=%+v", gotTransfer)
	}
	// Wait for the fast-failing background goroutine to settle before test exit.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		app.uiMu.Lock()
		busy := panel.busy
		app.uiMu.Unlock()
		if !busy {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSFTPDragDropSingleRegularFileValidation(t *testing.T) {
	tmp := t.TempDir()
	fileA := filepath.Join(tmp, "a.txt")
	fileB := filepath.Join(tmp, "b.txt")
	subDir := filepath.Join(tmp, "folder")
	if err := os.WriteFile(fileA, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("world"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(subDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// Single regular file succeeds.
	singleData, err := transfer.FileData(fileA)
	if err != nil {
		t.Fatal(err)
	}
	got, err := extractDroppedLocalFile(singleData)
	if err != nil || got != fileA {
		t.Fatalf("extractDroppedLocalFile(single) = (%q, %v), want %q", got, err, fileA)
	}

	// Multiple files are rejected.
	multiData, err := transfer.FileData(fileA, fileB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := extractDroppedLocalFile(multiData); err == nil || !strings.Contains(err.Error(), "单个普通文件") {
		t.Fatalf("expected multi-file rejection, got %v", err)
	}

	// Directory drop is rejected.
	dirData, err := transfer.FileData(subDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := extractDroppedLocalFile(dirData); err == nil || !strings.Contains(err.Error(), "文件夹") {
		t.Fatalf("expected directory rejection, got %v", err)
	}
}

func TestSFTPTransferProgressDockAndCancel(t *testing.T) {
	live := new(sshproxy.LiveSession)
	cancelled := false
	panel := &remoteFilePanel{
		live: live,
		list: sshproxy.RemoteDirectory{Path: "/srv"},
		busy: true,
		cancel: func() {
			cancelled = true
		},
		transfer: &activeTransfer{
			upload:   true,
			fileName: "release.tar.gz",
			copied:   512 * 1024,
			total:    1024 * 1024,
		},
	}
	tab := &SessionTab{id: 1, kind: tabKindSSH, status: "connected", conn: &TabConn{live: live}, host: store.Host{Name: "web"}, remoteFiles: panel}
	app := &App{unlocked: true, tabs: []*SessionTab{tab}}
	tester := ui.NewTester(app.renderWorkspace, 1180, 760)
	tester.Frame()
	for _, want := range []string{"上传 release.tar.gz", "50%", "512.0 KB / 1.0 MB", "取消"} {
		if !tester.HasText(want) {
			t.Fatalf("progress dock missing %q: %v", want, tester.Texts())
		}
	}
	if cancelled {
		t.Fatal("cancel should not fire before user clicks cancel")
	}
}

func TestSFTPNewFolderAndRenameModals(t *testing.T) {
	live := new(sshproxy.LiveSession)
	live.CancelSFTP() // ensure any accidental SFTP call fails fast without a real client
	panel := &remoteFilePanel{
		live: live,
		list: sshproxy.RemoteDirectory{Path: "/srv/app"},
	}
	tab := &SessionTab{id: 1, kind: tabKindSSH, status: "connected", conn: &TabConn{live: live}, host: store.Host{Name: "app"}, remoteFiles: panel}
	app := &App{unlocked: true, tabs: []*SessionTab{tab}}

	// Invalid folder name is rejected locally without closing the modal or starting SFTP.
	app.openNewFolderModal(panel)
	panel.newFolderName = "bad/name"
	app.submitNewFolder(tab, panel)
	if !panel.newFolderOpen || panel.newFolderErr == "" || panel.busy {
		t.Fatalf("expected local rejection for invalid folder name, open=%v err=%q busy=%v", panel.newFolderOpen, panel.newFolderErr, panel.busy)
	}

	// Render new folder modal.
	tester := ui.NewTester(app.renderWorkspace, 1180, 760)
	tester.Frame()
	if !tester.HasText("新建远程文件夹") || !tester.HasText(panel.newFolderErr) {
		t.Fatalf("new folder modal missing expected text: %v", tester.Texts())
	}
	panel.newFolderOpen = false

	// Rename modal rejects unchanged name and invalid name locally.
	entry := fakeFileInfo{name: "old.conf", mode: 0o644}
	app.openRenameModal(panel, entry)
	app.submitRename(tab, panel)
	if !panel.renameOpen || !strings.Contains(panel.renameErr, "相同") {
		t.Fatalf("expected unchanged rename rejection, got %q", panel.renameErr)
	}
	panel.renameNewName = "../escape"
	app.submitRename(tab, panel)
	if !panel.renameOpen || panel.renameErr == "" || panel.busy {
		t.Fatalf("expected invalid rename rejection, got %q", panel.renameErr)
	}
	tester.Frame()
	if !tester.HasText("重命名远程条目") || !tester.HasText("原名称：old.conf") {
		t.Fatalf("rename modal missing expected text: %v", tester.Texts())
	}
}

func TestSFTPInitialLoadErrorShowsRetryAndKeyboardNavigates(t *testing.T) {
	live := new(sshproxy.LiveSession)
	panel := &remoteFilePanel{
		live:   live,
		failed: true,
		status: "SFTP 子系统不可用",
	}
	tab := &SessionTab{id: 1, kind: tabKindSSH, status: "connected", conn: &TabConn{live: live}, host: store.Host{Name: "app"}, remoteFiles: panel}
	app := &App{unlocked: true, tabs: []*SessionTab{tab}}
	tester := ui.NewTester(app.renderWorkspace, 1180, 760)
	tester.Frame()
	if tester.HasText("正在加载远程目录…") {
		t.Fatalf("failed initial load should not stay on loading spinner: %v", tester.Texts())
	}
	if !tester.HasText("SFTP 子系统不可用") || !tester.HasText("重试") {
		t.Fatalf("expected error message and 重试 button, got %v", tester.Texts())
	}

	// Keyboard Up/Down moves selection across visible rows.
	panel.failed = false
	panel.status = ""
	panel.list = sshproxy.RemoteDirectory{
		Path: "/opt/app",
		Entries: []fs.FileInfo{
			fakeFileInfo{name: "alpha.txt", size: 10, mode: 0o644},
			fakeFileInfo{name: "beta.txt", size: 20, mode: 0o644},
		},
	}
	tester.Frame()
	if err := tester.Click("alpha.txt"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	tester.Key(0, ui.KeyDown)
	tester.Frame()
	if panel.selectedName != "beta.txt" {
		t.Fatalf("KeyDown selected %q, want beta.txt", panel.selectedName)
	}
	tester.Key(0, ui.KeyUp)
	tester.Frame()
	if panel.selectedName != "alpha.txt" {
		t.Fatalf("KeyUp selected %q, want alpha.txt", panel.selectedName)
	}
}

func TestSFTPPreflightAfterWorkerCleanup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX server paths")
	}
	dir := t.TempDir()
	remote := filepath.Join(dir, "file")
	if err := os.WriteFile(remote, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	app, tab := newEditorTestApp(t, dir)
	panel := &remoteFilePanel{live: tab.conn.liveSession(), list: sshproxy.RemoteDirectory{Path: dir}}
	tr := fileTransfer{local: filepath.Join(t.TempDir(), "download"), remote: remote}
	app.runUI(func() {
		tab.remoteFiles = panel
		app.finishTransferPicker(tab, panel, dir, tr, nil)
	})
	waitIdle := func() {
		t.Helper()
		waitCond(t, 3*time.Second, func() bool {
			app.uiMu.Lock()
			defer app.uiMu.Unlock()
			return !panel.busy
		}, "SFTP preflight and transfer")
	}
	waitIdle()
	if data, err := os.ReadFile(tr.local); err != nil || string(data) != "content" {
		t.Fatalf("download after preflight: %q, %v (status %q)", data, err, panel.status)
	}

	tr.upload = true
	app.runUI(func() { app.finishTransferPicker(tab, panel, dir, tr, nil) })
	waitIdle()
	if !panel.pendingOpen || panel.pending == nil || !panel.pending.overwrite || panel.pending.remote != remote {
		t.Fatalf("missing overwrite confirmation after remote preflight: %+v (%s)", panel.pending, panel.status)
	}
}

func TestSFTPPreflightCancelledBeforeUIResult(t *testing.T) {
	local := filepath.Join(t.TempDir(), "existing")
	if err := os.WriteFile(local, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		live := new(sshproxy.LiveSession)
		panel := &remoteFilePanel{live: live}
		tab := &SessionTab{id: 1, kind: tabKindSSH, status: "connected", conn: &TabConn{live: live}, remoteFiles: panel}
		app := &App{unlocked: true, tabs: []*SessionTab{tab}}
		tr := fileTransfer{local: local, remote: "/tmp/file"}
		app.runUI(func() {
			app.preflightRemoteTransfer(tab, panel, tr)
			panel.cancel()
		})
		synctest.Wait()
		if panel.busy || panel.pending != nil || panel.transfer != nil || panel.cancel != nil {
			t.Fatal("cancelled preflight prompted for overwrite or left a transfer active")
		}

		app.runUI(func() {
			app.preflightRemoteTransfer(tab, panel, tr)
			app.unlockEpoch.Add(1)
			panel.status = "new epoch"
		})
		synctest.Wait()
		if panel.status != "new epoch" || panel.pending != nil {
			t.Fatal("stale preflight updated the panel after a vault lock")
		}
	})
}

func transferPanelFixture() (*App, *SessionTab, *remoteFilePanel) {
	live := new(sshproxy.LiveSession)
	p := &remoteFilePanel{live: live, list: sshproxy.RemoteDirectory{Path: "/srv", Entries: []fs.FileInfo{fakeFileInfo{name: "a.txt", mode: 0o600}}}}
	tab := &SessionTab{id: 1, kind: tabKindSSH, host: store.Host{Name: "app"}, status: "connected", conn: &TabConn{live: live}, remoteFiles: p}
	a := &App{unlocked: true, tabs: []*SessionTab{tab}}
	return a, tab, p
}

func TestSFTPCloseFromEveryEntry(t *testing.T) {
	for _, source := range []string{"关闭文件抽屉", "关闭文件面板", "菜单", "命令面板"} {
		t.Run(source, func(t *testing.T) {
			app, pane, panel := transferPanelFixture()
			cancelCount := 0
			task := panel.beginTransferTask(func() { cancelCount++ }, false)
			panel.transfer = &activeTransfer{fileName: "a.txt", copied: 8, total: 10}
			panel.requestListFocus()
			view := ui.NewTester(app.renderWorkspace, 1280, 820)
			view.Frame()
			view.Key(0, ui.KeyEscape)
			view.Frame()
			if panel.confirmingClose() || pane.remoteFiles != panel || !view.HasText("80%") || cancelCount != 0 {
				t.Fatal("escape cancelled or discarded progress")
			}
			switch source {
			case "菜单":
				item := app.buildAppMenu("darwin").ItemByID(menuIDSFTPDrawer)
				item.Click(item, nil)
			case "命令面板":
				app.openCommandPalette()
				for _, item := range app.collectPaletteItems() {
					if item.id == "action:sftp" {
						app.executePaletteItem(item)
						break
					}
				}
			default:
				if err := view.Click(source); err != nil {
					t.Fatal(err)
				}
			}
			view.Frame()
			if !view.HasText("继续传输") || !panel.blocksWorkspace() || cancelCount != 0 {
				t.Fatalf("missing transfer confirmation: %v", view.Texts())
			}
			view.Key(0, ui.KeyEscape)
			view.Frame()
			if panel.confirmingClose() || panel.task != task || cancelCount != 0 || !view.HasText("80%") {
				t.Fatal("discarded close failed to preserve transfer")
			}
			app.toggleRemoteFiles(pane)
			view.Frame()
			if err := view.Click("取消并关闭"); err != nil {
				t.Fatal(err)
			}
			app.toggleRemoteFiles(pane)
			app.answerDrawerClose(pane, panel, task, true)
			if cancelCount != 1 || pane.remoteFiles != panel || !panel.transfer.cancelling {
				t.Fatal("dismissal must wait for a single cancellation")
			}
			app.finishTransferTask(pane, panel, task, false)
			if pane.remoteFiles != nil {
				t.Fatal("cancelled transfer left the drawer open")
			}
		})
	}
}

func TestSFTPHoldPreflightUntilCloseResolved(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		app, tab, panel := transferPanelFixture()
		tr := fileTransfer{remote: "/srv/a.txt", local: filepath.Join(t.TempDir(), "a.txt")}
		if err := os.WriteFile(tr.local, []byte("local"), 0o600); err != nil {
			t.Fatal(err)
		}
		app.runUI(func() {
			app.preflightRemoteTransfer(tab, panel, tr)
			app.toggleRemoteFiles(tab)
		})
		waitForDrawer(t, app, "queued preflight", func() bool { return panel.task != nil && panel.task.deferredCheck != nil })
		if panel.pending != nil || panel.transfer != nil || !panel.busy {
			t.Fatal("preflight continued while awaiting dismissal")
		}
		app.answerDrawerClose(tab, panel, panel.task, cancel)
		if cancel {
			if tab.remoteFiles != nil || panel.pending != nil || panel.busy {
				t.Fatal("cancelled preflight left a pending overwrite")
			}
			continue
		}
		if panel.pending == nil || !panel.pendingOpen || !panel.pending.overwrite {
			t.Fatal("resumed preflight bypassed overwrite confirmation")
		}
		view := ui.NewTester(app.renderWorkspace, 1280, 820)
		view.Frame()
		view.Key(0, ui.KeyEscape)
		view.Frame()
		if panel.pending != nil || tab.remoteFiles == nil || panel.transfer != nil {
			t.Fatal("escape in overwrite confirmation leaked to drawer")
		}
	}
}
