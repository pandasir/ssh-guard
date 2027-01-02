package desktopui

import (
	"testing"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

func TestSessionTabSwitchFromInventory(t *testing.T) {
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	app := newWorkspaceTestApp(t)
	app.platform = "darwin/arm64"
	app.hosts = []store.Host{
		{ID: 1, Name: "api", Username: "ops", Address: "192.0.2.1"},
		{ID: 2, Name: "web", Username: "ops", Address: "192.0.2.2"},
	}
	for _, host := range app.hosts {
		pane, err := app.newSSHPane(host)
		if err != nil {
			t.Fatal(err)
		}
		app.addWorkspaceTab(pane)
	}
	view := ui.NewTester(app.View, 960, 640)
	clickNavigation(t, view, "显示侧边栏")
	clickNavigation(t, view, "选择主机 web")
	clickNavigation(t, view, "搜索主机")
	if !view.Focused("搜索主机") || app.sidebar.selectedHost != 2 {
		t.Fatal("inventory did not receive focus")
	}
	view.Key(ui.Super, ui.Key1)
	view.Frame()
	if !view.Focused("Terminal") || app.activeSessionTab() != app.tabs[0] || !app.hostSearchVisible() || app.sidebar.selectedHost != 0 {
		t.Fatal("tab shortcut left focus or selection on the previous host")
	}
	if !view.HasText("ops@192.0.2.1") {
		t.Fatal("the active tab should complement the visible inventory name with its endpoint")
	}
}

func TestSessionTabsSidebarPreference(t *testing.T) {
	app := newWorkspaceTestApp(t)
	view := ui.NewTester(app.View, 960, 640)
	if !view.HasText("搜索主机") {
		t.Fatal("inventory missing before the first session")
	}
	app.saveUIPrefs()
	app.loadUIPrefs()
	app.addWorkspaceTab(&SessionTab{id: 1, host: store.Host{ID: 1, Name: "api"}})
	view.Frame()
	if app.sidebarVisible() || !view.HasText("切换会话 api") {
		t.Fatal("saving unrelated preferences disabled automatic sidebar collapse")
	}
	clickNavigation(t, view, "显示侧边栏")
	app.loadUIPrefs()
	app.addWorkspaceTab(&SessionTab{id: 2, host: store.Host{ID: 2, Name: "db"}})
	view.Frame()
	if !app.sidebarDocked || !view.HasText("隐藏侧边栏") {
		t.Fatal("manual sidebar expansion did not survive preference reload")
	}
}

func TestSessionTabsSplitGroupsAndOverflow(t *testing.T) {
	app := newWorkspaceTestApp(t)
	host := store.Host{ID: 1, Name: "prod-api-01"}
	addSplit := func(id int) *SessionTab {
		left := &SessionTab{id: id, host: host}
		app.addWorkspaceTab(left)
		group := left.workspace
		right := &SessionTab{id: id + 1, host: host, workspace: group}
		right.sequence = app.nextSessionSequence(right)
		group.root = &terminalPaneLayout{first: group.root, second: &terminalPaneLayout{pane: right}, percent: 50}
		app.tabs = append(app.tabs, right)
		app.focusTerminalPane(right)
		return right
	}
	first, second := addSplit(1), addSplit(3)
	view := ui.NewTester(app.View, 960, 640)
	clickNavigation(t, view, "切换会话 prod-api-01")
	if app.activeSessionTab() != first {
		t.Fatal("the first tab lost its active pane")
	}
	clickNavigation(t, view, "切换会话 prod-api-01 #2")
	if app.activeSessionTab() != second {
		t.Fatal("the second tab lost its active pane")
	}
	clickNavigation(t, view, "关闭会话 3")
	if len(app.tabs) != 2 || !second.closing || app.activeSessionTab() != first {
		t.Fatal("closing a tab must remove its entire split group only")
	}
	for id := 5; id <= 16; id++ {
		app.addWorkspaceTab(&SessionTab{id: id, host: host})
	}
	view.Frame()
	clickNavigation(t, view, "切换会话 prod-api-01 #13")
	clickNavigation(t, view, "关闭会话 16")
	clickNavigation(t, view, "会话选择器")
	if err := view.ChooseMenuItem("prod-api-01 · 右"); err != nil {
		t.Fatal(err)
	}
	clickNavigation(t, view, "切换会话 prod-api-01")
	clickNavigation(t, view, "新建")
	if err := view.ChooseMenuItem("快速连接"); err != nil {
		t.Fatal(err)
	}
}
