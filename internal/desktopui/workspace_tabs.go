package desktopui

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
)

const maxWorkspacePanes = 4

func (pane *SessionTab) promptTarget(name string) string {
	if pane == nil || pane.workspace == nil || pane.workspace.root.count() < 2 {
		return name
	}
	return fmt.Sprintf("窗格 %d · %s", pane.id, name)
}

type terminalWorkspaceTab struct {
	id     int
	root   *terminalPaneLayout
	active *SessionTab
}

// A layout node is either a pane or a split between two child layouts.
type terminalPaneLayout struct {
	pane          *SessionTab
	first, second *terminalPaneLayout
	vertical      bool
	percent       float32
}

func (a *App) splitTerminalPane(source *SessionTab, hostID int64, vertical bool) {
	if !a.unlocked || source == nil || source != a.activeSessionTab() || source.kind != tabKindSSH || source.closing {
		return
	}
	group := source.workspace
	if group == nil || group.root.count() >= maxWorkspacePanes {
		return
	}
	leaf := group.root.forPane(source)
	if leaf == nil {
		return
	}
	host := &source.host
	sameEphemeral := hostID == 0 && source.ephemeral
	if !sameEphemeral {
		var err error
		host, err = a.store.GetHost(hostID)
		if err != nil {
			a.pushToast("无法分屏", "读取主机配置失败: "+err.Error(), "error")
			return
		}
	}
	pane, err := a.newSSHPane(*host)
	if err != nil {
		a.pushToast("无法分屏", err.Error(), "error")
		return
	}
	if sameEphemeral {
		pane.ephemeral = true
		pane.ephemeralPass = slices.Clone(source.ephemeralPass)
		if source.ephemeralTrust != nil {
			trust := *source.ephemeralTrust
			pane.ephemeralTrust = &trust
		}
	}
	pane.workspace = group
	*leaf = terminalPaneLayout{
		first: &terminalPaneLayout{pane: source}, second: &terminalPaneLayout{pane: pane},
		vertical: vertical, percent: 50,
	}
	after := a.activeTab + 1
	for after < len(a.tabs) && a.tabs[after].workspace == group {
		after++
	}
	a.tabs = slices.Insert(a.tabs, after, pane)
	a.focusTerminalPane(pane)
	a.touchActivity()
	a.startTabDial(pane)
}

func (node *terminalPaneLayout) count() int {
	if node == nil {
		return 0
	}
	if node.pane != nil {
		return 1
	}
	return node.first.count() + node.second.count()
}

func (node *terminalPaneLayout) forPane(pane *SessionTab) *terminalPaneLayout {
	if node == nil || node.pane == pane {
		return node
	}
	if leaf := node.first.forPane(pane); leaf != nil {
		return leaf
	}
	return node.second.forPane(pane)
}

func (a *App) focusTerminalPane(pane *SessionTab) {
	a.activatePane(pane)
	if a.activeSessionTab() == pane {
		a.terminalFocus = pane.term
	}
}

func (a *App) closeWorkspaceTab(pane *SessionTab) {
	group := pane.workspace
	if group == nil {
		a.closeTabByID(pane.id)
		return
	}
	var panes []*SessionTab
	for _, open := range a.tabs {
		if open.workspace == group {
			panes = append(panes, open)
		}
	}
	a.closePanes(panes)
}

func (a *App) renderSplitMenu(c *ui.Context, pane *SessionTab) {
	if pane == nil || pane.kind != tabKindSSH || pane.workspace == nil {
		return
	}
	ui.PopoverMenuButton(c.Key("terminal-split"), "分屏", func(m *ui.Menu) {
		for _, direction := range []struct {
			label    string
			vertical bool
		}{{"左右分屏", false}, {"上下分屏", true}} {
			m.Submenu(direction.label, func(sub *ui.Menu) {
				if sub.Item("连接当前主机").Chosen() {
					a.splitTerminalPane(pane, pane.host.ID, direction.vertical)
				}
				for _, host := range a.hosts {
					if host.ID != pane.host.ID && sub.Item(fmt.Sprintf("%s · %s", host.Name, host.Address)).Chosen() {
						a.splitTerminalPane(pane, host.ID, direction.vertical)
					}
				}
			})
		}
	}).Disabled(pane.workspace.root.count() >= maxWorkspacePanes)
}

func (a *App) renderTerminalLayout(c *ui.Context, active *SessionTab) {
	if active.workspace == nil || active.workspace.root.pane != nil {
		a.renderTerminalPane(c, active)
		return
	}
	a.renderTerminalSplit(c, active.workspace.root)
}

func (a *App) renderTerminalSplit(c *ui.Context, node *terminalPaneLayout) {
	if pane := node.pane; pane != nil {
		ui.Column(c.Key(pane.id)).Fill().Children(func() {
			ui.Row(c.Key("pane-title")).Height(30).Padding(0, 8).Gap(5).
				AlignItems(ui.Center).Justify(ui.SpaceBetween).Background(colTabStripBg).Children(func() {
				label := pane.displayName()
				if pane.authPrompt != nil {
					label += " · 待认证"
				}
				if pane.guardPrompt != nil {
					label += " · 待确认"
				}
				button := subtleButton(c.Key("activate-pane"), label, 3, 6).Label(fmt.Sprintf("切换窗格 %d %s", pane.id, pane.displayName()))
				if pane == a.activeSessionTab() {
					button.Border(1, colTextSecondary)
				}
				if button.Clicked() {
					a.focusTerminalPane(pane)
					a.touchActivity()
				}
				if subtleButton(c.Key("close-pane"), "×", 3, 6).Label(fmt.Sprintf("关闭窗格 %d", pane.id)).Clicked() {
					a.closeTabByID(pane.id)
				}
			})
			a.renderTerminalPane(c, pane)
		})
		return
	}
	first := func() { a.renderTerminalSplit(c, node.first) }
	second := func() { a.renderTerminalSplit(c, node.second) }
	if node.vertical {
		ui.SplitVerticalPercent(c.Key(node), &node.percent, first, second).Grow(1).Fill().SplitReset(50)
	} else {
		ui.SplitPercent(c.Key(node), &node.percent, first, second).Grow(1).Fill().SplitReset(50)
	}
}

func (a *App) addWorkspaceTab(pane *SessionTab) {
	pane.workspace = &terminalWorkspaceTab{
		id: pane.id, root: &terminalPaneLayout{pane: pane}, active: pane,
	}
	a.tabs = append(a.tabs, pane)
	a.selectSessionTab(len(a.tabs) - 1)
}

func (a *App) activatePane(pane *SessionTab) {
	for i, open := range a.tabs {
		if open == pane {
			a.selectSessionTab(i)
			return
		}
	}
}

func (node *terminalPaneLayout) firstPane() *SessionTab {
	if node == nil {
		return nil
	}
	if node.pane != nil {
		return node.pane
	}
	return node.first.firstPane()
}

func (node *terminalPaneLayout) without(pane *SessionTab) *terminalPaneLayout {
	if node == nil || node.pane == pane {
		return nil
	}
	if node.pane != nil {
		return node
	}
	node.first = node.first.without(pane)
	node.second = node.second.without(pane)
	if node.first == nil {
		return node.second
	}
	if node.second == nil {
		return node.first
	}
	return node
}
