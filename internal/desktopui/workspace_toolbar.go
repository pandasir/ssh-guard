package desktopui

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

func workspaceIcon(paths string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">` + paths + `</svg>`))
}

var (
	iconSidebarSVG     = workspaceIcon(`<rect x="2.5" y="4" width="19" height="16" rx="3"/><path d="M9 4v16M5.5 8h.5m-.5 4h.5"/>`)
	iconPlusSVG        = workspaceIcon(`<path d="M12 4v16M4 12h16"/>`)
	iconCloseSVG       = workspaceIcon(`<path d="M6 6l12 12M18 6L6 18"/>`)
	iconSearchSVG      = workspaceIcon(`<circle cx="10.5" cy="10.5" r="6.75"/><path d="M16 16l5 5"/>`)
	iconExpandPaneSVG  = workspaceIcon(`<path d="M4 9V4h5m6 0h5v5m0 6v5h-5m-6 0H4v-5"/>`)
	iconRestorePaneSVG = workspaceIcon(`<path d="M4 9h5V4m6 0v5h5m0 6h-5v5m-6 0v-5H4"/>`)
	iconSyncSVG        = workspaceIcon(`<rect x="2" y="4" width="20" height="16" rx="3"/><path d="M12 4v16M5.5 10l2 2-2 2m10-4 2 2-2 2"/>`)
	iconForwardSVG     = workspaceIcon(`<path d="M3 8h16m-4-4 4 4-4 4m6 4H5m4 4-4-4 4-4"/>`)
	iconMonitorSVG     = workspaceIcon(`<path d="M2 12h5l3-8 4 16 3-8h5"/>`)
	iconQueueSVG       = workspaceIcon(`<path d="M3 6h12m-12 6h8m-8 6h8m6-9v11m-4-4 4 4 4-4"/>`)
)

func (a *App) renderToolbar(c *ui.Context, active *SessionTab) {
	blocked := a.hasOtherBlockingModal(active)
	ui.Row(c.Key("workspace-toolbar")).Height(40).FillWidth().Padding(0, 9).Gap(4).
		AlignItems(ui.Center).Background(colTopBarBg).BorderWidth(0, 0, 1, 0).BorderColor(colDivider).
		Children(func() {
			side := a.tr("显示侧边栏", "Show Sidebar")
			if a.sidebarVisible() {
				side = a.tr("隐藏侧边栏", "Hide Sidebar")
			}
			sideTip := side + " (" + a.paletteShortcut("⌘B", "Ctrl+Shift+B") + ")"
			iconToolButtonWithTip(c.Key("toggle-sidebar"), iconSidebarSVG, side, sideTip, false, blocked).
				KeepFocus().OnClick(a.toggleSidebar)
			iconToolButton(c.Key("workspace-new"), iconPlusSVG, a.tr("新建", "New"), false, blocked).
				PopoverMenuButton(a.newSessionMenu)
			palette := a.tr("命令面板", "Command Palette")
			paletteTip := palette + " (" + a.paletteShortcut("⌘K", "Ctrl+Shift+K") + ")"
			iconToolButtonWithTip(c.Key("workspace-palette"), iconSearchSVG, palette, paletteTip, false, !a.canOpenPalette()).
				KeepFocus().OnClick(a.toggleCommandPalette)
			if active == nil {
				return
			}
			a.renderSessionSelector(c, active)
			ui.Spacer(c)
			ui.Row(c.Key(active.id)).Gap(4).AlignItems(ui.Center).Shrink(0).Disabled(blocked).Children(func() {
				a.renderSessionActions(c, active)
				iconToolButton(c.Key("session-more"), iconMoreSVG, a.tr("会话操作", "Session Actions"), false).
					PopoverMenuButton(func(m *ui.Menu) { a.sessionMenu(m, active) })
			})
		})
}

func (a *App) newSessionMenu(m *ui.Menu) {
	if a.hasOtherBlockingModal(a.activeSessionTab()) {
		return
	}
	if m.Item(a.tr("快速连接", "Quick Connect")).Chosen() {
		a.openQuickConnection(0, "")
	}
	if m.Item(a.tr("新建本地终端", "New Local Terminal")).Chosen() {
		a.openLocalTerminal()
	}
	if len(a.hosts) > 0 && m.Item(a.tr("连接主机", "Connect to Host")).Chosen() {
		a.showHostInventory()
	}
	if len(a.connectableBastions()) > 0 && m.Item(a.tr("跳板临时直连", "Quick Jump")).Chosen() {
		a.openQuickJumpModal(0)
	}
	m.Separator()
	if m.Item(a.tr("添加主机", "Add Host")).Chosen() {
		a.openAddHostModal()
	}
	if m.Item(a.tr("导入 OpenSSH 配置", "Import OpenSSH Config")).Chosen() {
		a.openHostImport()
	}
	m.Separator()
	if m.Item(a.tr("工作区…", "Workspaces...")).Chosen() {
		a.openWorkspaces()
	}
}

func (a *App) renderSessionActions(c *ui.Context, tab *SessionTab) {
	switch {
	case tab.hardwareWaiting && tab.status == "connecting":
		ui.Text(c, a.tr("请触碰安全密钥", "Touch security key")).FontSize(12).TextColor(colWarn).SingleLine()
		subtleButton(c, a.tr("取消硬件签名", "Cancel Signing"), 4, 8).OnClick(func() {
			a.cancelConnectingTab(tab)
			tab.statusText = a.tr("硬件签名已取消", "Hardware signing canceled")
		})
	case tab.autoReconnecting:
		subtleButton(c, a.tr("取消重连", "Cancel Reconnect"), 4, 8).Tooltip(tab.statusText).
			OnClick(func() { a.cancelAutoReconnectByUser(tab) })
	case tab.status == "idle" || tab.status == "error":
		label := a.tr("重连", "Reconnect")
		if tab.kind == tabKindLocal {
			label = a.tr("重启终端", "Restart")
		}
		subtleButton(c, label, 4, 8).Tooltip(tab.statusText).OnClick(a.reconnectOrRestartActiveTab)
	}
	if tab.kind != tabKindSSH {
		return
	}
	if a.canToggleSyncInput() {
		a.renderSyncControl(c, tab)
		if a.isActivePaneZoomed() {
			iconToolButton(c, iconRestorePaneSVG, a.tr("还原分屏", "Restore Panes"), true).OnClick(a.toggleWorkspacePaneZoom)
		}
	}
	if live := recordingSession(tab); live != nil && live.RecordingPaused() {
		subtleButton(c, a.tr("录制已暂停", "Paused"), 4, 8).Tooltip(a.tr("恢复录制", "Resume Recording")).OnClick(a.toggleActiveRecording)
	}
	if tab.conn != nil && tab.status == "connected" {
		if n := tab.conn.liveSession().ActiveForwardCount(); n > 0 {
			label := a.trf("端口转发 (%d)", "Forwards (%d)", n)
			ui.ButtonBase(c.Key("active-forwards")).Label(label).Tooltip(label).Padding(4, 6).Radius(6).
				Cursor(ui.CursorPointer).Background(colSurfaceBtn).OnClick(func() { a.openForwardPanel(tab) }).Children(func() {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, iconForwardSVG).Size(16, 16).TextColor(colAccentText)
					ui.Text(c, strconv.Itoa(n)).FontSize(12).TextColor(colTextPrimary)
				})
			})
		}
	}
	a.renderSplitMenu(c, tab)
	if canMonitor(tab) {
		iconToolButton(c.Key("server-monitor"), iconMonitorSVG, a.monitorLabel(), a.monitor != nil).
			OnClick(func() { a.toggleMonitor(tab) })
	}
	if tab.supportsSSHChannels() && (tab.status == "connected" || tab.remoteFiles != nil) {
		label := a.tr("远程文件", "Remote Files")
		if tab.remoteFiles != nil && a.monitor == nil {
			label = a.tr("关闭文件面板", "Close SFTP")
		}
		iconToolButton(c.Key("session-files"), iconFolderSVG, label, tab.remoteFiles != nil && a.monitor == nil).
			OnClick(func() { a.toggleRemoteFiles(tab) })
	}
}

func (a *App) renderSyncControl(c *ui.Context, tab *SessionTab) {
	shortcut := a.paletteShortcut("⌘⇧I", "Ctrl+Shift+I")
	if !a.isSyncInputActive() {
		label := a.tr("同步输入", "Sync Input")
		iconToolButtonWithTip(c, iconSyncSVG, label, label+" ("+shortcut+")", false).OnClick(a.toggleWorkspaceSyncInput)
		return
	}
	targets := a.syncRecipients(tab)
	names := make([]string, 0, len(targets))
	for _, target := range targets {
		names = append(names, a.paneLabel(target.pane))
	}
	label := a.trf("同步输入 %d", "Sync %d", len(targets))
	subtleButton(c, label, 4, 8).Background(colWarnBg).Border(1, colWarnBorder).
		Tooltip(strings.Join(names, "\n")).PopoverMenuButton(func(m *ui.Menu) {
		if m.Item(a.tr("关闭同步输入", "Stop Sync Input")).Chosen() {
			a.toggleWorkspaceSyncInput()
		}
		if len(names) > 0 {
			m.Separator()
		}
		for _, name := range names {
			m.Item(name).Checked(true).Disabled(true)
		}
	})
}

func (a *App) sessionMenu(m *ui.Menu, tab *SessionTab) {
	if a.activeSessionTab() != tab || a.hasOtherBlockingModal(tab) {
		return
	}
	if m.Item(a.tr("查找终端内容", "Find in Terminal")).Disabled(!a.canFindTerminal(tab)).Chosen() {
		a.openTerminalFind()
	}
	if m.Item(a.tr("命令片段", "Snippets")).Chosen() {
		a.openSnippetPanel()
	}
	if supportsHistory(tab) && m.Item(a.tr("命令历史", "Command History")).Chosen() {
		a.openHistory()
	}
	if tab.kind == tabKindSSH {
		if m.Item(a.tr("传输队列", "Transfer Queue")).Chosen() {
			a.openTransferQueue()
		}
		if tab.ephemeral {
			a.temporaryHostMenu(m, tab)
		}
		if tab.supportsSSHChannels() && tab.status == "connected" && m.Item(a.tr("端口转发", "Port Forwarding")).Chosen() {
			a.openForwardPanel(tab)
		}
		if live := recordingSession(tab); live != nil {
			label := a.tr("暂停录制", "Pause Recording")
			if live.RecordingPaused() {
				label = a.tr("恢复录制", "Resume Recording")
			}
			if m.Item(label).Chosen() {
				a.toggleActiveRecording()
			}
		}
		if a.canZoomActivePane() {
			if m.Item(a.tr("放大当前窗格", "Zoom Pane")).Checked(a.isActivePaneZoomed()).Chosen() {
				a.toggleWorkspacePaneZoom()
			}
		}
	}
	m.Separator()
	closeLabel := a.tr("断开连接", "Disconnect")
	if tab.kind == tabKindLocal {
		closeLabel = a.tr("关闭终端", "Close Terminal")
	} else if a.canZoomActivePane() {
		closeLabel = a.tr("关闭当前窗格", "Close Pane")
		if m.Item(a.tr("关闭整组", "Close Group")).Disabled(!a.canCloseSessions()).Chosen() {
			a.closeActiveTab()
		}
	}
	if m.Item(closeLabel).Disabled(!a.canCloseSessions()).Chosen() {
		a.closeActivePane()
	}
}
