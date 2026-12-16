package desktopui

import (
	"strings"

	"ssh-guard/internal/termhighlight"

	"github.com/egoist/mygo"
)

const (
	menuIDAppAbout          = "app.about"
	menuIDAppCheckUpdates   = "app.check_updates"
	menuIDNewLocal          = "session.new_local"
	menuIDNewHost           = "session.new_host"
	menuIDQuickJump         = "session.quick_jump"
	menuIDImportConfig      = "session.import_ssh_config"
	menuIDReconnect         = "session.reconnect"
	menuIDCloseTab          = "session.close_tab"
	menuIDCloseWorkspaceTab = "session.close_workspace_tab"
	menuIDCloseAllTabs      = "session.close_all"
	menuIDOpenDataDir       = "session.open_data_dir"
	menuIDSessionQuit       = "session.quit"
	menuIDTerminalFind      = "terminal.find"
	menuIDSnippets          = "terminal.snippets"
	menuIDClearScreen       = "terminal.clear_screen"
	menuIDClearScrollback   = "terminal.clear_scrollback"
	menuIDSplitRight        = "terminal.split_right"
	menuIDSplitDown         = "terminal.split_down"
	menuIDPrevPane          = "terminal.prev_pane"
	menuIDNextPane          = "terminal.next_pane"
	menuIDPaneZoom          = "terminal.pane_zoom"
	menuIDForwardPanel      = "terminal.forward_panel"
	menuIDSFTPDrawer        = "terminal.sftp_drawer"
	menuIDZoomIn            = "terminal.zoom_in"
	menuIDZoomOut           = "terminal.zoom_out"
	menuIDZoomReset         = "terminal.zoom_reset"
	menuIDHighlightToggle   = "terminal.highlight_toggle"
	menuIDHighlightLinux    = "terminal.highlight_linux"
	menuIDHighlightLogs     = "terminal.highlight_logs"
	menuIDHighlightNetwork  = "terminal.highlight_network"
	menuIDHighlightOff      = "terminal.highlight_off"
	menuIDHighlightRules    = "terminal.highlight_rules"
	menuIDTerminalPrefs     = "terminal.prefs"
	menuIDToggleSidebar     = "view.toggle_sidebar"
	menuIDPrevTab           = "view.prev_tab"
	menuIDNextTab           = "view.next_tab"
	menuIDLockVault         = "security.lock_vault"
	menuIDVaultExport       = "security.export_vault"
	menuIDVaultRestore      = "security.restore_vault"
	menuIDVaultRotate       = "security.rotate_vault"
	menuIDSSHKeys           = "security.ssh_keys"
	menuIDGuardRules        = "security.guard_rules"
	menuIDRecordToggle      = "security.record_toggle"
	menuIDRecordings        = "security.recordings"
	menuIDAuditLogs         = "security.audit_logs"
	menuIDHelpAbout         = "help.about"
	menuIDHelpCheckUpdates  = "help.check_updates"
)

// menuState is a comparable snapshot of all app state that drives native menu
// enabled and checked flags. Diffing against lastMenuState avoids redundant
// native menu rebuilds on steady-state frames.
type menuState struct {
	unlocked       bool
	canLock        bool
	canRestore     bool
	hasBastions    bool
	hasTabs        bool
	canFind        bool
	canSnippets    bool
	canClear       bool
	canSplit       bool
	canCyclePane   bool
	paneZoomed     bool
	canCycleTab    bool
	canForward     bool
	canSFTP        bool
	canReconnect   bool
	sidebarVisible bool
	canZoomIn       bool
	canZoomOut      bool
	canResetZoom    bool
	canHighlight    bool
	highlightScheme string
	canRecord       bool
	recordingOn     bool
}

func isDarwinGOOS(goos string) bool {
	return goos == "darwin" || strings.HasPrefix(goos, "darwin/")
}

func menuShortcut(goos, macAccel, otherAccel string) string {
	if isDarwinGOOS(goos) {
		return macAccel
	}
	return otherAccel
}

func (a *App) openDataDirAsync() {
	if !a.unlocked {
		return
	}
	a.touchActivity()
	dir := a.dataDir
	openFn := a.openDirFn
	go func() {
		if err := openFn(dir); err != nil {
			a.runUI(func() {
				a.pushToast("无法打开数据目录", err.Error(), "error")
			})
		}
	}()
}

// buildAppMenu constructs the cross-platform native OS menu bar for the target
// GOOS with conflict-free terminal keyboard accelerators.
func (a *App) buildAppMenu(goos string) *mygo.Menu {
	sessionItems := []*mygo.MenuItem{
		{
			ID:          menuIDNewLocal,
			Label:       "新建本地终端",
			Accelerator: menuShortcut(goos, "Cmd+T", "Ctrl+Shift+T"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					a.openLocalTerminal()
					a.syncAppMenu()
				})
			},
		},
		{
			ID:          menuIDNewHost,
			Label:       "新建 SSH 主机…",
			Accelerator: menuShortcut(goos, "Cmd+N", "Ctrl+Shift+N"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if !a.unlocked {
						return
					}
					a.touchActivity()
					a.openAddHostModal()
					a.syncAppMenu()
				})
			},
		},
		{
			ID:          menuIDQuickJump,
			Label:       "跳板临时直连…",
			Accelerator: menuShortcut(goos, "Cmd+Shift+J", "Ctrl+Shift+J"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if !a.unlocked || len(a.bastionHosts()) == 0 {
						return
					}
					a.touchActivity()
					a.openQuickJumpModal(0)
					a.syncAppMenu()
				})
			},
		},
		{
			ID:    menuIDImportConfig,
			Label: "导入 OpenSSH 配置…",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(a.openHostImport)
			},
		},
		mygo.Separator(),
		{
			ID:          menuIDReconnect,
			Label:       "重连 / 重启当前会话",
			Accelerator: menuShortcut(goos, "Cmd+R", "Ctrl+Shift+R"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					a.reconnectOrRestartActiveTab()
					a.syncAppMenu()
				})
			},
		},
		{
			ID:          menuIDCloseTab,
			Label:       "关闭当前窗格",
			Accelerator: menuShortcut(goos, "Cmd+W", "Ctrl+Shift+W"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					a.closeActivePane()
					a.syncAppMenu()
				})
			},
		},
		{
			ID:          menuIDCloseWorkspaceTab,
			Label:       "关闭当前标签页",
			Accelerator: menuShortcut(goos, "Cmd+Shift+W", "Ctrl+Alt+Shift+W"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					a.closeActiveTab()
					a.syncAppMenu()
				})
			},
		},
		{
			ID:          menuIDCloseAllTabs,
			Label:       "关闭所有会话…",
			Accelerator: menuShortcut(goos, "Cmd+Alt+W", "Ctrl+Alt+W"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					a.requestCloseAllTabs()
					a.syncAppMenu()
				})
			},
		},
		mygo.Separator(),
		{
			ID:    menuIDOpenDataDir,
			Label: "打开数据目录…",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					a.openDataDirAsync()
				})
			},
		},
	}
	if !isDarwinGOOS(goos) {
		sessionItems = append(sessionItems,
			mygo.Separator(),
			&mygo.MenuItem{
				ID:    menuIDSessionQuit,
				Label: "退出",
				Role:  mygo.RoleQuit,
			},
		)
	}

	terminalItems := []*mygo.MenuItem{
		{
			ID:          menuIDTerminalFind,
			Label:       "查找终端内容…",
			Accelerator: menuShortcut(goos, "Cmd+F", "Ctrl+Shift+F"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(a.openTerminalFind)
			},
		},
		{
			ID:          menuIDSnippets,
			Label:       "命令片段…",
			Accelerator: menuShortcut(goos, "Cmd+Shift+P", "Ctrl+Shift+P"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(a.openSnippetPanel)
			},
		},
		{
			ID:    menuIDForwardPanel,
			Label: "端口转发…",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if active := a.activeSessionTab(); active != nil && active.kind == tabKindSSH && active.status == "connected" && !a.hasBlockingModal(active) {
						a.openForwardPanel(active)
					}
				})
			},
		},
		{
			ID:    menuIDSFTPDrawer,
			Label: "切换远程文件面板",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if active := a.activeSessionTab(); active != nil && active.kind == tabKindSSH && (active.status == "connected" || active.remoteFiles != nil) && !a.hasBlockingModal(active) {
						a.toggleRemoteFiles(active)
					}
				})
			},
		},
		mygo.Separator(),
		{
			ID:          menuIDSplitRight,
			Label:       "向右分屏",
			Accelerator: menuShortcut(goos, "Cmd+D", "Ctrl+Shift+D"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if cur := a.activeSessionTab(); cur != nil && a.canSplitActiveSSH() && !a.hasBlockingModal(cur) {
						a.splitTerminalPane(cur, cur.host.ID, false)
						a.syncAppMenu()
					}
				})
			},
		},
		{
			ID:          menuIDSplitDown,
			Label:       "向下分屏",
			Accelerator: menuShortcut(goos, "Cmd+Shift+D", "Ctrl+Alt+D"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if cur := a.activeSessionTab(); cur != nil && a.canSplitActiveSSH() && !a.hasBlockingModal(cur) {
						a.splitTerminalPane(cur, cur.host.ID, true)
						a.syncAppMenu()
					}
				})
			},
		},
		{
			ID:          menuIDPrevPane,
			Label:       "上一个窗格",
			Accelerator: menuShortcut(goos, "Cmd+Alt+Left", "Ctrl+Alt+Left"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if !a.hasBlockingModal(a.activeSessionTab()) {
						a.cycleWorkspacePane(-1)
						a.syncAppMenu()
					}
				})
			},
		},
		{
			ID:          menuIDNextPane,
			Label:       "下一个窗格",
			Accelerator: menuShortcut(goos, "Cmd+Alt+Right", "Ctrl+Alt+Right"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if !a.hasBlockingModal(a.activeSessionTab()) {
						a.cycleWorkspacePane(1)
						a.syncAppMenu()
					}
				})
			},
		},
		{
			ID:          menuIDPaneZoom,
			Label:       "缩放当前窗格",
			Type:        mygo.MenuItemCheckbox,
			Accelerator: menuShortcut(goos, "Cmd+Shift+Enter", "Ctrl+Shift+Enter"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if !a.hasBlockingModal(a.activeSessionTab()) {
						a.toggleWorkspacePaneZoom()
						a.syncAppMenu()
					}
				})
			},
		},
		mygo.Separator(),
		{
			ID:          menuIDClearScreen,
			Label:       "清屏",
			Accelerator: menuShortcut(goos, "Cmd+K", "Ctrl+Shift+K"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if !a.hasBlockingModal(a.activeSessionTab()) {
						a.clearActiveTerminalScreen()
					}
				})
			},
		},
		{
			ID:    menuIDClearScrollback,
			Label: "清除回滚历史",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if !a.hasBlockingModal(a.activeSessionTab()) {
						a.clearActiveTerminalScrollback()
					}
				})
			},
		},
		mygo.Separator(),
		{
			Label: "语法高亮",
			Submenu: []*mygo.MenuItem{
				{
					ID:          menuIDHighlightToggle,
					Label:       "切换当前窗格高亮",
					Accelerator: menuShortcut(goos, "Cmd+Shift+H", "Ctrl+Shift+H"),
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						a.runUI(a.toggleActiveTabHighlight)
					},
				},
				mygo.Separator(),
				{
					ID:    menuIDHighlightLinux,
					Label: "Linux / Shell",
					Type:  mygo.MenuItemCheckbox,
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						a.runUI(func() { a.setActiveTabHighlightScheme(termhighlight.SchemeLinux) })
					},
				},
				{
					ID:    menuIDHighlightLogs,
					Label: "日志（Logs）",
					Type:  mygo.MenuItemCheckbox,
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						a.runUI(func() { a.setActiveTabHighlightScheme(termhighlight.SchemeLogs) })
					},
				},
				{
					ID:    menuIDHighlightNetwork,
					Label: "网络设备（Network）",
					Type:  mygo.MenuItemCheckbox,
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						a.runUI(func() { a.setActiveTabHighlightScheme(termhighlight.SchemeNetwork) })
					},
				},
				{
					ID:    menuIDHighlightOff,
					Label: "关闭",
					Type:  mygo.MenuItemCheckbox,
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						a.runUI(func() { a.setActiveTabHighlightScheme(termhighlight.SchemeOff) })
					},
				},
				mygo.Separator(),
				{
					ID:    menuIDHighlightRules,
					Label: "自定义规则与标签绑定…",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						a.runUI(func() {
							a.openHighlightRulesModal()
							a.syncAppMenu()
						})
					},
				},
			},
		},
		mygo.Separator(),
		{
			ID:          menuIDZoomIn,
			Label:       "增大字号",
			Accelerator: menuShortcut(goos, "Cmd+=", "Ctrl+="),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					a.zoomTerminalFont(1)
					a.syncAppMenu()
				})
			},
		},
		{
			ID:          menuIDZoomOut,
			Label:       "减小字号",
			Accelerator: menuShortcut(goos, "Cmd+-", "Ctrl+-"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					a.zoomTerminalFont(-1)
					a.syncAppMenu()
				})
			},
		},
		{
			ID:          menuIDZoomReset,
			Label:       "重置字号",
			Accelerator: menuShortcut(goos, "Cmd+0", "Ctrl+0"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					a.resetTerminalFont()
					a.syncAppMenu()
				})
			},
		},
		mygo.Separator(),
		{
			ID:    menuIDTerminalPrefs,
			Label: "终端偏好设置...",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					a.openTerminalPrefsModal()
					a.syncAppMenu()
				})
			},
		},
	}

	viewItems := []*mygo.MenuItem{
		{
			ID:          menuIDToggleSidebar,
			Label:       "显示主机侧边栏",
			Type:        mygo.MenuItemCheckbox,
			Checked:     !a.sidebarHidden,
			Accelerator: menuShortcut(goos, "Cmd+B", "Ctrl+Shift+B"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					a.toggleSidebar()
					a.syncAppMenu()
				})
			},
		},
		mygo.Separator(),
		{
			ID:          menuIDPrevTab,
			Label:       "上一个标签页",
			Accelerator: menuShortcut(goos, "Cmd+Shift+[", "Ctrl+Shift+PageUp"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if !a.hasBlockingModal(a.activeSessionTab()) {
						a.cycleWorkspaceTab(-1)
						a.syncAppMenu()
					}
				})
			},
		},
		{
			ID:          menuIDNextTab,
			Label:       "下一个标签页",
			Accelerator: menuShortcut(goos, "Cmd+Shift+]", "Ctrl+Shift+PageDown"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if !a.hasBlockingModal(a.activeSessionTab()) {
						a.cycleWorkspaceTab(1)
						a.syncAppMenu()
					}
				})
			},
		},
		mygo.Separator(),
		{
			Label: "切换全屏",
			Role:  mygo.RoleToggleFullScreen,
		},
	}

	securityItems := []*mygo.MenuItem{
		{
			ID:    menuIDVaultExport,
			Label: "导出加密备份…",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() { a.openVaultDialog(vaultExport) })
			},
		},
		{
			ID:    menuIDVaultRestore,
			Label: "从加密备份恢复…",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() { a.openVaultDialog(vaultRestore) })
			},
		},
		{
			ID:    menuIDVaultRotate,
			Label: "更换主密码…",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() { a.openVaultDialog(vaultRotate) })
			},
		},
		mygo.Separator(),
		{
			ID:    menuIDSSHKeys,
			Label: "SSH 密钥库…",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(a.openSSHKeyEditor)
			},
		},
		{
			ID:          menuIDLockVault,
			Label:       "立即锁定凭证库",
			Accelerator: menuShortcut(goos, "Cmd+Shift+L", "Ctrl+Shift+L"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if !a.unlocked {
						return
					}
					a.LockVault("")
					a.syncAppMenu()
				})
			},
		},
		mygo.Separator(),
		{
			ID:    menuIDGuardRules,
			Label: "命令守卫规则…",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.runUI(func() { a.openGuardRules() }) },
		},
		{
			ID:    menuIDRecordToggle,
			Label: "录制当前会话",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if !a.unlocked {
						return
					}
					a.toggleActiveRecording()
				})
			},
		},
		{
			ID:          menuIDRecordings,
			Label:       "会话录像列表…",
			Accelerator: menuShortcut(goos, "Cmd+Shift+R", "Ctrl+Alt+R"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if !a.unlocked {
						return
					}
					a.touchActivity()
					a.openRecordingsModal()
				})
			},
		},
		{
			ID:          menuIDAuditLogs,
			Label:       "安全审计日志…",
			Accelerator: menuShortcut(goos, "Cmd+Shift+A", "Ctrl+Shift+A"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if !a.unlocked {
						return
					}
					a.touchActivity()
					a.openAuditModal()
				})
			},
		},
	}

	helpItems := []*mygo.MenuItem{
		{
			ID:    menuIDHelpAbout,
			Label: "关于 SSH-Guard",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					a.openAboutModal()
				})
			},
		},
		{
			ID:    menuIDHelpCheckUpdates,
			Label: "检查更新…",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					a.openAboutAndCheckUpdates()
				})
			},
		},
	}

	var top []*mygo.MenuItem
	if isDarwinGOOS(goos) {
		top = append(top, &mygo.MenuItem{
			Label: "SSH-Guard",
			Submenu: []*mygo.MenuItem{
				{
					ID:    menuIDAppAbout,
					Label: "关于 SSH-Guard",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						a.runUI(func() {
							a.openAboutModal()
						})
					},
				},
				{
					ID:    menuIDAppCheckUpdates,
					Label: "检查更新…",
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						a.runUI(func() {
							a.openAboutAndCheckUpdates()
						})
					},
				},
				mygo.Separator(),
				{Role: mygo.RoleHide},
				{Role: mygo.RoleHideOthers},
				{Role: mygo.RoleUnhide},
				mygo.Separator(),
				{Role: mygo.RoleQuit},
			},
		})
	}

	top = append(top,
		&mygo.MenuItem{Label: "会话", Submenu: sessionItems},
		&mygo.MenuItem{Label: "编辑", Role: mygo.RoleEditMenu},
		&mygo.MenuItem{Label: "终端", Submenu: terminalItems},
		&mygo.MenuItem{Label: "视图", Submenu: viewItems},
		&mygo.MenuItem{Label: "安全", Submenu: securityItems},
	)

	if isDarwinGOOS(goos) {
		top = append(top, &mygo.MenuItem{Label: "窗口", Role: mygo.RoleWindowMenu})
	} else {
		top = append(top, &mygo.MenuItem{Label: "帮助", Submenu: helpItems})
	}
	return mygo.NewMenu(top)
}

func (a *App) computeMenuState() menuState {
	unlocked := a.unlocked && a.vaultDialog == nil
	active := a.activeSessionTab()
	hasTabs := unlocked && len(a.tabs) > 0
	blocking := a.hasBlockingModal(active)
	canReconnect := unlocked && !blocking && active != nil && !active.closing && (active.status == "idle" || active.status == "error")
	canRecord, recordingOn := false, false
	if unlocked && !blocking {
		if live := a.activeRecordingSession(); live != nil {
			canRecord, recordingOn = true, !live.RecordingPaused()
		}
	}
	fontSize := a.terminalFontSize()

	return menuState{
		unlocked:       unlocked,
		canLock:        a.unlocked,
		canRestore:     !a.initialized && a.vaultDialog == nil,
		hasBastions:    unlocked && len(a.bastionHosts()) > 0,
		hasTabs:        hasTabs,
		canFind:        a.canFindTerminal(active),
		canSnippets:    unlocked && !a.hasSecurityPromptOpen(active),
		canClear:       hasTabs && !blocking,
		canSplit:       unlocked && !blocking && a.canSplitActiveSSH(),
		canCyclePane:   unlocked && !blocking && active != nil && active.workspace != nil && active.workspace.root.count() >= 2,
		paneZoomed:     unlocked && a.isActivePaneZoomed(),
		canCycleTab:    unlocked && !blocking && len(a.workspaceTabs()) >= 2,
		canForward:     unlocked && !blocking && active != nil && active.kind == tabKindSSH && active.status == "connected",
		canSFTP:        unlocked && !blocking && active != nil && active.kind == tabKindSSH && (active.status == "connected" || active.remoteFiles != nil),
		canReconnect:   canReconnect,
		sidebarVisible: !a.sidebarHidden,
		canZoomIn:       unlocked && fontSize < MaxTerminalFontSize,
		canZoomOut:      unlocked && fontSize > MinTerminalFontSize,
		canResetZoom:    unlocked && fontSize != DefaultTerminalFontSize,
		canHighlight:    hasTabs && !blocking,
		highlightScheme: a.resolveTabHighlightScheme(active),
		canRecord:       canRecord,
		recordingOn:     recordingOn,
	}
}

// syncAppMenu updates native menu item enabled/checked states only when the
// computed menuState differs from the last applied snapshot. Returns true when
// an update was applied.
func (a *App) syncAppMenu() bool {
	if a.appMenu == nil {
		return false
	}
	next := a.computeMenuState()
	if a.menuStateReady && next == a.lastMenuState {
		return false
	}

	setEnabled := func(id string, enabled bool) {
		if it := a.appMenu.ItemByID(id); it != nil {
			it.SetEnabled(enabled)
		}
	}

	setEnabled(menuIDNewLocal, next.unlocked)
	setEnabled(menuIDNewHost, next.unlocked)
	setEnabled(menuIDQuickJump, next.hasBastions)
	setEnabled(menuIDImportConfig, next.unlocked)
	setEnabled(menuIDReconnect, next.canReconnect)
	setEnabled(menuIDCloseTab, next.hasTabs)
	setEnabled(menuIDCloseWorkspaceTab, next.hasTabs)
	setEnabled(menuIDCloseAllTabs, next.hasTabs)
	setEnabled(menuIDOpenDataDir, next.unlocked)

	setEnabled(menuIDTerminalFind, next.canFind)
	setEnabled(menuIDSnippets, next.canSnippets)
	setEnabled(menuIDForwardPanel, next.canForward)
	setEnabled(menuIDSFTPDrawer, next.canSFTP)
	setEnabled(menuIDSplitRight, next.canSplit)
	setEnabled(menuIDSplitDown, next.canSplit)
	setEnabled(menuIDPrevPane, next.canCyclePane)
	setEnabled(menuIDNextPane, next.canCyclePane)
	if it := a.appMenu.ItemByID(menuIDPaneZoom); it != nil {
		it.SetEnabled(next.canCyclePane)
		it.SetChecked(next.paneZoomed)
	}
	setEnabled(menuIDClearScreen, next.canClear)
	setEnabled(menuIDClearScrollback, next.canClear)
	setEnabled(menuIDZoomIn, next.canZoomIn)
	setEnabled(menuIDZoomOut, next.canZoomOut)
	setEnabled(menuIDZoomReset, next.canResetZoom)
	setEnabled(menuIDHighlightToggle, next.canHighlight)
	for _, pair := range []struct {
		id     string
		scheme string
	}{
		{menuIDHighlightLinux, termhighlight.SchemeLinux},
		{menuIDHighlightLogs, termhighlight.SchemeLogs},
		{menuIDHighlightNetwork, termhighlight.SchemeNetwork},
		{menuIDHighlightOff, termhighlight.SchemeOff},
	} {
		if it := a.appMenu.ItemByID(pair.id); it != nil {
			it.SetEnabled(next.canHighlight)
			it.SetChecked(next.canHighlight && next.highlightScheme == pair.scheme)
		}
	}
	setEnabled(menuIDHighlightRules, next.unlocked)
	setEnabled(menuIDTerminalPrefs, next.unlocked)

	if it := a.appMenu.ItemByID(menuIDToggleSidebar); it != nil {
		it.SetEnabled(next.unlocked)
		it.SetChecked(next.sidebarVisible)
	}
	setEnabled(menuIDPrevTab, next.canCycleTab)
	setEnabled(menuIDNextTab, next.canCycleTab)

	setEnabled(menuIDLockVault, next.canLock)
	setEnabled(menuIDVaultExport, next.unlocked)
	setEnabled(menuIDVaultRestore, next.canRestore)
	setEnabled(menuIDVaultRotate, next.unlocked)
	setEnabled(menuIDSSHKeys, next.unlocked)
	setEnabled(menuIDGuardRules, next.unlocked)
	if it := a.appMenu.ItemByID(menuIDRecordToggle); it != nil {
		it.SetEnabled(next.canRecord)
		it.SetChecked(next.canRecord && next.recordingOn)
	}
	setEnabled(menuIDRecordings, next.unlocked)
	setEnabled(menuIDAuditLogs, next.unlocked)

	a.lastMenuState = next
	a.menuStateReady = true
	return true
}
