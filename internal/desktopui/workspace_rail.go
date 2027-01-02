package desktopui

import "github.com/egoist/mygo/ui"

const workspaceRailWidth float32 = 48

var (
	iconAgent              = workspaceIcon(`<path d="M10 3c1.2 5.6 2 6.8 7 8-5 1.2-5.8 2.4-7 8-1.2-5.6-2-6.8-7-8 5-1.2 5.8-2.4 7-8ZM19 2v5m-2.5-2.5h5M18 16v5m-2.5-2.5h5"/>`)
	iconRailHostsSVG       = workspaceIcon(`<rect x="3" y="3" width="18" height="7" rx="1.5"/><rect x="3" y="14" width="18" height="7" rx="1.5"/><path d="M6.5 6.5h1m-1 11h1"/>`)
	iconRailTerminalSVG    = workspaceIcon(`<rect x="2.5" y="4" width="19" height="16" rx="3"/><path d="M7 9l3 3-3 3m6 0h4"/>`)
	iconRailHistorySVG     = workspaceIcon(`<path d="M3 5v5h5M3.6 10a8.5 8.5 0 1 1 1 7M12 7.5V12l3.2 2.2"/>`)
	iconRailPreferencesSVG = workspaceIcon(`<path d="M3 6h3m4 0h11M3 12h11m4 0h3M3 18h5m4 0h9"/><circle cx="8" cy="6" r="2"/><circle cx="16" cy="12" r="2"/><circle cx="10" cy="18" r="2"/>`)
)

func (a *App) renderWorkspaceRail(c *ui.Context, active *SessionTab) {
	blocked := a.hasOtherBlockingModal(active)
	button := func(key string, icon *ui.SVG, label, tip string, selected bool) ui.Element {
		return iconToolButtonWithTip(c.Key(key), icon, label, tip, selected, blocked).Size(34, 34).Radius(8)
	}
	ui.Column(c.Key("workspace-rail")).Width(workspaceRailWidth).FillHeight().Shrink(0).
		Background(colors(c).CanvasBg).AlignItems(ui.Center).Padding(8, 0).Gap(7).Children(func() {
		visible := a.sidebarVisible()
		label, toggle := a.tr("显示侧边栏", "Show Sidebar"), a.showHostInventory
		if visible {
			label, toggle = a.tr("隐藏侧边栏", "Hide Sidebar"), a.toggleSidebar
		}
		tip := label + " (" + a.paletteShortcut("⌘B", "Ctrl+Shift+B") + ")"
		hosts := button("hosts", iconRailHostsSVG, label, tip, visible).Expanded(visible).KeepFocus().OnClick(toggle)
		// Treat the overlay's toggle as part of the overlay until click release.
		a.sidebar.togglePressed = hosts.PressedInside()

		if active.supportsSSHChannels() && (active.status == "connected" || active.remoteFiles != nil) {
			open := active.remoteFiles != nil && a.monitor == nil
			label := a.tr("远程文件", "Remote Files")
			if open {
				label = a.tr("关闭文件面板", "Close SFTP")
			}
			button("files", iconFolderSVG, label, label, open).OnClick(func() { a.toggleRemoteFiles(active) })
		}
		if canMonitor(active) {
			label := a.monitorLabel()
			button("monitor", iconMonitorSVG, label, label, a.monitor != nil).OnClick(func() { a.toggleMonitor(active) })
		}
		if active != nil {
			ui.Box(c).Size(20, 1).Background(colors(c).Divider)
			if a.canDiagnose(active) {
				label := a.tr("AI 排查", "AI Diagnosis")
				selected := a.aiChat != nil && a.aiChat.diagnose
				tool := button("ai-diagnose", iconAgent, label, label, selected).OnClick(a.openAgent)
				if !selected && active.waitingForAgent() {
					tool.Background(colors(c).WarnBg).Tooltip(a.tr("排查等待确认", "Diagnosis needs input"))
				}
			}
			label := a.tr("命令片段", "Snippets")
			tip := label + " (" + a.paletteShortcut("⌘⇧P", "Ctrl+Shift+P") + ")"
			button("snippets", iconRailTerminalSVG, label, tip, a.snippets != nil).OnClick(a.openSnippetPanel)
		}
		if supportsHistory(active) {
			label := a.tr("命令历史", "Command History")
			button("history", iconRailHistorySVG, label, label, a.history.dialog != nil).OnClick(a.openHistory)
		}
		if len(a.observations) > 0 {
			label := a.tr("观察任务", "Observations")
			button("observations", iconObservation, label, label, a.observation != nil).OnClick(a.showObservations)
		}

		ui.Spacer(c)
		guard := a.tr("命令守卫规则", "Command Guard Rules")
		button("guard", iconShieldLockSVG, guard, guard, a.guardRules != nil).OnClick(a.openGuardRules)
		button("navigation-more", iconRailPreferencesSVG, a.tr("更多", "More"), a.tr("偏好设置与更多操作", "Preferences and More"), a.termPrefsModal != nil).Menu(a.sidebarMenu)
		lock := a.tr("锁定", "Lock")
		button("navigation-lock", iconLockSVG, lock, lock+" ("+a.paletteShortcut("⌘⇧L", "Ctrl+Shift+L")+")", false).
			OnClick(func() { a.LockVault("") })
	})
}
