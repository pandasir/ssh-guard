package desktopui

import (
	"testing"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func TestWorkspaceRailHostNavigation(t *testing.T) {
	app := newUnlockedTestApp(t)
	app.hosts = []store.Host{{ID: 1, Name: "api"}, {ID: 2, Name: "db"}}
	pane := &SessionTab{id: 1, host: app.hosts[0]}
	app.addWorkspaceTab(pane)
	app.sidebarHidden = true
	view := ui.NewTester(app.View, 1280, 820)
	for _, width := range []int{1280, 960} {
		if width == 960 {
			pane.remoteFiles = &remoteFilePanel{}
		}
		view.SetSize(width, 640)
		view.Frame()
		button, ok := view.Find("显示侧边栏")
		if !ok || button.X < 0 || button.X+button.W > workspaceRailWidth {
			t.Fatalf("missing host button on the rail at %d: %v", width, button)
		}
		clickNavigation(t, view, "显示侧边栏")
		if !view.Focused("搜索主机") || app.sidebarOverlay != (width == 960) {
			t.Fatalf("host search focus or layout at %d: %v", width, view.Texts())
		}
		clickNavigation(t, view, "选择主机 db")
		if app.activeSessionTab() != pane || app.sidebar.selectedHost != 2 {
			t.Fatal("browsing inventory changed the terminal target")
		}
		clickNavigation(t, view, "会话")
		clickNavigation(t, view, "隐藏侧边栏")
		if app.sidebarVisible() || !view.HasText("锁定") {
			t.Fatalf("rail did not close the session tree at %d", width)
		}
	}
}

func TestWorkspaceRailActiveTools(t *testing.T) {
	app := newUnlockedTestApp(t)
	pane := &SessionTab{id: 1, host: store.Host{ID: 1, Name: "api"}}
	app.addWorkspaceTab(pane)
	view := ui.NewTester(app.View, 960, 640)
	clickNavigation(t, view, "命令历史")
	if app.history.dialog == nil || app.history.pane != pane {
		t.Fatal("history did not target the active host")
	}
	app.closeHistoryDialog()
	app.addWorkspaceTab(&SessionTab{id: 2, kind: tabKindLocal})
	view.Frame()
	if view.HasText("命令历史") || view.HasText("远程文件") || view.HasText("资源监控") {
		t.Fatal("local terminal retained remote tools")
	}
	clickNavigation(t, view, "命令片段")
	if app.snippets == nil || app.snippets.pane != app.activeSessionTab() {
		t.Fatal("snippets did not follow the active terminal")
	}
	app.closeSnippetPanel()
	view.Frame()
	clickNavigation(t, view, "命令守卫规则")
	if app.guardRules == nil {
		t.Fatal("guard rules did not open from the rail")
	}
}
