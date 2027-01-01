package desktopui

import (
	"io/fs"
	"strings"
	"testing"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

func TestCommandPaletteSearchExecuteAndGuards(t *testing.T) {
	app := newUnlockedTestApp(t)

	// Add a host to test fuzzy host matching.
	app.openAddHostModal()
	app.hostModal.name = "prod-api-01"
	app.hostModal.address = "10.20.30.40"
	app.hostModal.port = "22"
	app.hostModal.username = "deploy"
	app.hostModal.authType = store.AuthPassword
	app.hostModal.password = "secret-pass"
	app.saveHostForm()
	if app.hostOpen {
		t.Fatalf("saveHostForm failed: %s", app.hostModal.errMsg)
	}

	// Security prompt blocks opening palette.
	app.tofuOpen = true
	app.openCommandPalette()
	if app.commandPalette != nil {
		t.Fatal("expected palette blocked while TOFU prompt is open")
	}
	app.tofuOpen = false

	// Toggle open.
	app.toggleCommandPalette()
	if app.commandPalette == nil || !app.commandPalette.open {
		t.Fatal("expected command palette open")
	}
	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()
	if !tester.HasText("prod-api-01") {
		t.Fatalf("expected host in palette, got %v", tester.Texts())
	}

	// Bilingual fuzzy search matches both Chinese & English keywords.
	items := app.collectPaletteItems()
	zhMatches := filterPaletteItems(items, "侧边栏")
	if len(zhMatches) == 0 || zhMatches[0].id != "action:toggle_sidebar" {
		t.Fatalf("expected Chinese query '侧边栏' to match toggle_sidebar, got %+v", zhMatches)
	}
	enMatches := filterPaletteItems(items, "sidebar")
	if len(enMatches) == 0 || enMatches[0].id != "action:toggle_sidebar" {
		t.Fatalf("expected English query 'sidebar' to match toggle_sidebar, got %+v", enMatches)
	}
	ipMatches := filterPaletteItems(items, "10.20.30.40")
	if len(ipMatches) == 0 || ipMatches[0].title != "prod-api-01" {
		t.Fatalf("expected IP query to match prod-api-01, got %+v", ipMatches)
	}

	// Execute toggle_sidebar action.
	if app.sidebarHidden {
		t.Fatal("expected sidebar initially visible")
	}
	app.executePaletteItem(enMatches[0])
	if !app.sidebarHidden {
		t.Fatal("expected sidebar toggled hidden")
	}
	if app.commandPalette != nil {
		t.Fatal("expected palette closed after executing item")
	}

	// Execute switch_lang action.
	app.openCommandPalette()
	langMatches := filterPaletteItems(app.collectPaletteItems(), "english")
	if len(langMatches) == 0 {
		t.Fatal("expected switch_lang match")
	}
	app.executePaletteItem(langMatches[0])
	if app.language() != LangEn {
		t.Fatalf("expected language switched to English, got %q", app.language())
	}

	// LockVault clears open palette.
	app.openCommandPalette()
	if app.commandPalette == nil {
		t.Fatal("expected palette open")
	}
	app.LockVault("test")
	if app.commandPalette != nil {
		t.Fatal("expected palette cleared on LockVault")
	}
}

func TestCommandPaletteSelectionAndStaleTarget(t *testing.T) {
	app := newUnlockedTestApp(t)
	app.platform = "darwin/arm64"
	host := store.Host{ID: 5, Name: "prod-api-01", Username: "ops", Address: "10.0.0.9", Port: 22}
	app.hosts = []store.Host{host}
	first := &SessionTab{id: 1, host: host, status: "connected"}
	second := &SessionTab{id: 2, host: host, status: "connected"}
	app.addWorkspaceTab(first)
	second.workspace = first.workspace
	first.workspace.root = &terminalPaneLayout{first: first.workspace.root, second: &terminalPaneLayout{pane: second}}
	app.tabs = append(app.tabs, second)
	app.addWorkspaceTab(&SessionTab{id: 3, kind: tabKindLocal, title: "Local #1"})
	view := ui.NewTester(app.View, 1280, 820)
	view.Key(ui.Super, ui.KeyK)
	view.Type(host.Name)
	view.Frame()
	p := app.commandPalette
	if p == nil || p.selectedID != "tab:1" || !view.HasText("切换 prod-api-01 · 左") || !view.HasText("切换 prod-api-01 · 右") || !view.HasText("新建连接 prod-api-01") {
		t.Fatalf("expected existing panes before new connection: %v", view.Texts())
	}
	view.Key(0, ui.KeyDown)
	if p.selectedID != "tab:2" {
		t.Fatalf("down selected %q", p.selectedID)
	}
	view.Key(0, ui.KeyEnter)
	if app.activeSessionTab() != second || len(app.tabs) != 3 || app.commandPalette != nil {
		t.Fatal("Enter should only focus the chosen pane")
	}

	app.setLanguage(LangEn)
	view.Key(ui.Super, ui.KeyK)
	view.Type(host.Address)
	view.Frame()
	if app.commandPalette == nil || app.commandPalette.selectedID != "tab:1" || !view.HasText("Switch prod-api-01 · Left") || !view.HasText("New Connection prod-api-01") {
		t.Fatalf("unexpected English search results: %v", view.Texts())
	}
	app.closeTabByID(first.id)
	view.Frame()
	view.Key(0, ui.KeyEnter)
	if app.commandPalette == nil || len(app.tabs) != 2 {
		t.Fatal("disappearing item redirected Enter to its successor")
	}
	view.Key(0, ui.KeyDown)
	if app.commandPalette.selectedID != "tab:2" {
		t.Fatalf("failed to reselect after removal: %s", app.commandPalette.selectedID)
	}
	view.Key(0, ui.KeyEscape)
	if app.commandPalette != nil {
		t.Fatal("Escape should dismiss the palette even with a non-empty query")
	}
	other := host
	other.ID, other.Address = 8, "10.0.0.12"
	app.hosts = append(app.hosts, other)
	choices := filterPaletteItems(app.collectPaletteItems(), host.Name)
	if len(choices) != 3 || choices[0].pane != second || !strings.Contains(choices[1].title, host.Address) || !strings.Contains(choices[2].title, other.Address) {
		t.Fatalf("saved namesakes need distinct endpoint fields: %+v", choices)
	}
}

func TestCommandPaletteRestoresInitiatingControl(t *testing.T) {
	app := newUnlockedTestApp(t)
	app.platform = "darwin/arm64"
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	term, err := terminal.New(terminal.Options{Conn: newBlockedReplayConn(), NoBlink: true})
	if err != nil {
		t.Fatal(err)
	}
	pane := &SessionTab{id: 1, host: store.Host{ID: 42, Name: "logs"}, term: term, conn: newTabConn(nil)}
	app.addWorkspaceTab(pane)
	view := ui.NewTester(app.View, 1280, 820)
	escapeTo := func(label string) {
		t.Helper()
		if !view.Focused(label) {
			t.Fatalf("initial focus %s missing (terminal=%v, files=%v)", label, view.Focused("Terminal"), pane.remoteFiles.keyboardFocused())
		}
		view.Key(ui.Super, ui.KeyK)
		view.Frame()
		if app.commandPalette == nil || !view.HasText("搜索主机、会话或操作") {
			t.Fatalf("palette failed to open over %s: %v", label, view.Texts())
		}
		p := app.commandPalette
		view.Key(0, ui.KeyEscape)
		view.Frame()
		if app.commandPalette != nil || !view.Focused(label) {
			t.Fatalf("cancel failed to restore %s (terminal=%v, files=%v, fromFiles=%v, fromHostSearch=%v)", label, view.Focused("Terminal"), pane.remoteFiles.keyboardFocused(), p.fromFiles != nil, p.fromHostSearch)
		}
	}
	escapeTo("Terminal")
	app.showHostInventory()
	view.Frame()
	escapeTo("搜索主机")
	if err := view.Click("命令面板"); err != nil {
		t.Fatal(err)
	}
	if app.commandPalette == nil || !app.commandPalette.fromHostSearch {
		t.Fatal("toolbar action lost the invoking search field")
	}
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if !view.Focused("搜索主机") {
		t.Fatal("toolbar-initiated search didn't restore the invoking field")
	}
	app.focusTerminalPane(pane)
	view.Frame()
	live := new(sshproxy.LiveSession)
	pane.status = "connected"
	pane.conn.live = live
	defer func() { pane.conn.live = nil }()
	panel := &remoteFilePanel{live: live, list: sshproxy.RemoteDirectory{
		Path: "/logs", Entries: []fs.FileInfo{fakeFileInfo{name: "access.log"}},
	}}
	pane.remoteFiles = panel
	panel.requestListFocus()
	view.Frame()
	escapeTo("文件列表")
	view.Key(ui.Super, ui.KeyK)
	pane.remoteFiles = nil
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if panel.focusList || !view.Focused("Terminal") {
		t.Fatal("a vanished drawer requested keyboard focus")
	}
	view.Key(ui.Super, ui.KeyK)
	pane.conn.live = nil
	app.LockVault("")
	view.Frame()
	if app.commandPalette != nil || app.terminalFocus != nil || app.hostSearchFocused() {
		t.Fatal("palette restored stale focus after locking")
	}
}

func TestCommandPaletteAndMenuRespectBlockingDialogs(t *testing.T) {
	for _, platform := range []string{"darwin/arm64", "darwin/amd64", "windows/amd64", "linux/amd64"} {
		t.Run(platform, func(t *testing.T) {
			app := newUnlockedTestApp(t)
			app.platform = platform
			app.appMenu = app.buildAppMenu(platform)
			pane := &SessionTab{id: 1, status: "connected"}
			app.addWorkspaceTab(pane)
			app.syncAppMenu()
			item := app.appMenu.ItemByID(menuIDCommandPalette)
			if !item.IsEnabled() || (strings.HasPrefix(platform, "darwin") && item.Accelerator != "Cmd+K") || (!strings.HasPrefix(platform, "darwin") && item.Accelerator != "Ctrl+Shift+K") {
				t.Fatalf("palette accelerator %q", item.Accelerator)
			}
			check := func(name string) {
				t.Helper()
				app.syncAppMenu()
				for _, id := range []string{menuIDCommandPalette, menuIDCloseTab, menuIDCloseWorkspaceTab, menuIDCloseAllTabs} {
					action := app.appMenu.ItemByID(id)
					if action.IsEnabled() {
						t.Fatalf("%s enabled during %s", id, name)
					}
					// Even callbacks queued before the menu was disabled must recheck.
					action.Click(nil, nil)
					if app.commandPalette != nil || app.closeAllAsk || app.activeSessionTab() != pane {
						t.Fatalf("%s interrupted %s", id, name)
					}
				}
			}
			app.tofuOpen = true
			check("host verification")
			app.tofuOpen = false
			pane.authPrompt = &authChallengeDialog{}
			check("authentication")
			pane.authPrompt = nil
			pane.guardPrompt = &guardConfirmationDialog{}
			check("command guard")
			pane.guardPrompt = nil
			app.pastePreview = &pastePreviewDialog{}
			check("paste")
			app.pastePreview = nil
			pane.remoteFiles = &remoteFilePanel{pending: &fileTransfer{}}
			check("overwrite")
			pane.remoteFiles = &remoteFilePanel{editor: &remoteTextEditor{}}
			check("file editor")
			pane.remoteFiles = nil
			app.syncAppMenu()
			if !item.IsEnabled() || !app.appMenu.ItemByID(menuIDCloseTab).IsEnabled() {
				t.Fatal("menu remained disabled after dismissing dialogs")
			}
			app.addWorkspaceTab(&SessionTab{id: 2, status: "connected"})
			app.appMenu.ItemByID(menuIDCloseTab).Click(nil, nil)
			if app.activeSessionTab() != pane || len(app.tabs) != 1 {
				t.Fatal("single close must preserve the previous session")
			}
		})
	}
}
