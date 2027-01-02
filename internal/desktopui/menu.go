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
	menuIDQuickConnect      = "session.quick_connect"
	menuIDImportConfig      = "session.import_ssh_config"
	menuIDImportClient      = "session.import_client"
	menuIDTunnelManager     = "terminal.background_tunnels"
	menuIDRunScript         = "terminal.run_script"
	menuIDReconnect         = "session.reconnect"
	menuIDCloseTab          = "session.close_tab"
	menuIDCloseWorkspaceTab = "session.close_workspace_tab"
	menuIDCloseAllTabs      = "session.close_all"
	menuIDOpenDataDir       = "session.open_data_dir"
	menuIDSessionQuit       = "session.quit"
	menuIDTerminalFind      = "terminal.find"
	menuIDCommandPalette    = "view.command_palette"
	menuIDGenerateCommand   = "terminal.ai_generate"
	menuIDAIChat            = "terminal.ai_chat"
	menuIDAgent             = "terminal.agent"
	menuIDAIComplete        = "terminal.ai_complete"
	menuIDAISettings        = "terminal.ai_settings"
	menuIDSnippets          = "terminal.snippets"
	menuIDSyncInput         = "terminal.sync_input"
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
	menuIDLangZhCN          = "view.lang_zh_cn"
	menuIDLangEn            = "view.lang_en"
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
	unlocked        bool
	canLock         bool
	canRestore      bool
	hasBastions     bool
	canClose        bool
	canFind         bool
	canSnippets     bool
	canGenerate     bool
	canDiagnose     bool
	canCompleteAI   bool
	canClear        bool
	canSplit        bool
	canCyclePane    bool
	paneZoomed      bool
	syncInputOn     bool
	canCycleTab     bool
	canForward      bool
	canSFTP         bool
	canReconnect    bool
	sidebarVisible  bool
	canZoomIn       bool
	canZoomOut      bool
	canResetZoom    bool
	canHighlight    bool
	highlightScheme string
	canRecord       bool
	recordingOn     bool
	canPalette      bool
	lang            string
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
				a.pushToast(a.tr("无法打开数据目录", "Failed to open data directory"), err.Error(), "error")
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
			Label:       a.tr("新建本地终端", "New Local Terminal"),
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
			Label:       a.tr("新建 SSH 主机…", "New SSH Host..."),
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
			ID:          menuIDQuickConnect,
			Label:       a.tr("快速连接…", "Quick Connect..."),
			Accelerator: menuShortcut(goos, "Cmd+Shift+O", "Ctrl+Shift+O"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() { a.openQuickConnection(0, "") })
			},
		},
		{
			ID:          menuIDQuickJump,
			Label:       a.tr("跳板临时直连…", "Quick Jump..."),
			Accelerator: menuShortcut(goos, "Cmd+Shift+J", "Ctrl+Shift+J"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if !a.unlocked || a.hasOtherBlockingModal(a.activeSessionTab()) || len(a.connectableBastions()) == 0 {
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
			Label: a.tr("导入 OpenSSH 配置…", "Import OpenSSH Config..."),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(a.openHostImport)
			},
		},
		{
			ID:    menuIDImportClient,
			Label: a.tr("从其他客户端导入…", "Import from Other Clients..."),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.runUI(a.openClientImport) },
		},
		mygo.Separator(),
		{
			ID:          menuIDReconnect,
			Label:       a.tr("重连 / 重启当前会话", "Reconnect / Restart Session"),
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
			Label:       a.tr("关闭当前窗格", "Close Pane"),
			Accelerator: menuShortcut(goos, "Cmd+W", "Ctrl+Shift+W"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if a.canCloseSessions() {
						a.closeActivePane()
					}
					a.syncAppMenu()
				})
			},
		},
		{
			ID:          menuIDCloseWorkspaceTab,
			Label:       a.tr("关闭当前会话组", "Close Session Group"),
			Accelerator: menuShortcut(goos, "Cmd+Shift+W", "Ctrl+Alt+Shift+W"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if a.canCloseSessions() {
						a.closeActiveTab()
					}
					a.syncAppMenu()
				})
			},
		},
		{
			ID:          menuIDCloseAllTabs,
			Label:       a.tr("关闭所有会话…", "Close All Sessions..."),
			Accelerator: menuShortcut(goos, "Cmd+Alt+W", "Ctrl+Alt+W"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if a.canCloseSessions() {
						a.requestCloseAllTabs()
					}
					a.syncAppMenu()
				})
			},
		},
		mygo.Separator(),
		{
			ID:    menuIDOpenDataDir,
			Label: a.tr("打开数据目录…", "Open Data Directory..."),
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
				Label: a.tr("退出", "Quit"),
				Role:  mygo.RoleQuit,
			},
		)
	}

	terminalItems := []*mygo.MenuItem{
		{
			ID:          menuIDTerminalFind,
			Label:       a.tr("查找终端内容…", "Find..."),
			Accelerator: menuShortcut(goos, "Cmd+F", "Ctrl+Shift+F"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(a.openTerminalFind)
			},
		},
		{
			ID:          menuIDGenerateCommand,
			Label:       a.tr("AI 生成命令…", "Generate Command with AI…"),
			Accelerator: menuShortcut(goos, "Cmd+I", "Ctrl+Alt+I"),
			Click:       func(_ *mygo.MenuItem, _ *mygo.Window) { a.runUI(a.generateCommand) },
		},
		{
			ID:    menuIDAgent,
			Label: a.tr("AI 排查", "AI Diagnosis"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.runUI(a.openAgent) },
		},
		{
			ID:    menuIDAIChat,
			Label: a.tr("AI 对话", "AI Chat"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.runUI(a.toggleAIChat) },
		},
		{
			ID:    menuIDAIComplete,
			Label: a.tr("AI 补全命令…", "Complete Command with AI…"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.runUI(a.completeCommand) },
		},
		{
			ID:          menuIDSnippets,
			Label:       a.tr("命令片段…", "Snippets..."),
			Accelerator: menuShortcut(goos, "Cmd+Shift+P", "Ctrl+Shift+P"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(a.openSnippetPanel)
			},
		},
		{
			ID:    menuIDRunScript,
			Label: a.tr("批量执行…", "Run on Hosts..."),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.runUI(a.openScriptPanel) },
		},
		{
			ID:    menuIDTunnelManager,
			Label: a.tr("后台隧道…", "Background Tunnels..."),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.runUI(a.openTunnelManager) },
		},
		{
			ID:    menuIDForwardPanel,
			Label: a.tr("端口转发…", "Port Forwarding..."),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if active := a.activeSessionTab(); active.supportsSSHChannels() && active.status == "connected" && !a.hasBlockingModal(active) {
						a.openForwardPanel(active)
					}
				})
			},
		},
		{
			ID:    menuIDSFTPDrawer,
			Label: a.tr("切换远程文件面板", "Toggle SFTP Drawer"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if active := a.activeSessionTab(); active.supportsSSHChannels() && (active.status == "connected" || active.remoteFiles != nil) && !a.hasBlockingModal(active) {
						a.toggleRemoteFiles(active)
					}
				})
			},
		},
		mygo.Separator(),
		{
			ID:          menuIDSplitRight,
			Label:       a.tr("向右分屏", "Split Right"),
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
			Label:       a.tr("向下分屏", "Split Down"),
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
			Label:       a.tr("上一个窗格", "Previous Pane"),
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
			Label:       a.tr("下一个窗格", "Next Pane"),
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
			Label:       a.tr("缩放当前窗格", "Zoom Active Pane"),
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
		{
			ID:          menuIDSyncInput,
			Label:       a.tr("同步输入到所有窗格", "Sync Input Across Panes"),
			Type:        mygo.MenuItemCheckbox,
			Accelerator: menuShortcut(goos, "Cmd+Shift+I", "Ctrl+Shift+I"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					if !a.hasBlockingModal(a.activeSessionTab()) {
						a.toggleWorkspaceSyncInput()
						a.syncAppMenu()
					}
				})
			},
		},
		mygo.Separator(),
		{
			ID:          menuIDClearScreen,
			Label:       a.tr("清屏", "Clear Screen"),
			Accelerator: menuShortcut(goos, "Cmd+Shift+K", "Ctrl+Alt+K"),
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
			Label: a.tr("清除回滚历史", "Clear Scrollback"),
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
			Label: a.tr("语法高亮", "Syntax Highlighting"),
			Submenu: []*mygo.MenuItem{
				{
					ID:          menuIDHighlightToggle,
					Label:       a.tr("切换当前窗格高亮", "Toggle Pane Highlighting"),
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
					Label: a.tr("日志（Logs）", "Logs"),
					Type:  mygo.MenuItemCheckbox,
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						a.runUI(func() { a.setActiveTabHighlightScheme(termhighlight.SchemeLogs) })
					},
				},
				{
					ID:    menuIDHighlightNetwork,
					Label: a.tr("网络设备（Network）", "Network"),
					Type:  mygo.MenuItemCheckbox,
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						a.runUI(func() { a.setActiveTabHighlightScheme(termhighlight.SchemeNetwork) })
					},
				},
				{
					ID:    menuIDHighlightOff,
					Label: a.tr("关闭", "Off"),
					Type:  mygo.MenuItemCheckbox,
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						a.runUI(func() { a.setActiveTabHighlightScheme(termhighlight.SchemeOff) })
					},
				},
				mygo.Separator(),
				{
					ID:    menuIDHighlightRules,
					Label: a.tr("自定义规则与标签绑定…", "Custom Rules & Tag Bindings..."),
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
			Label:       a.tr("增大字号", "Increase Font Size"),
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
			Label:       a.tr("减小字号", "Decrease Font Size"),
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
			Label:       a.tr("重置字号", "Reset Font Size"),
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
			ID:    menuIDAISettings,
			Label: a.tr("AI 设置…", "AI Settings…"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.runUI(a.openAISettings) },
		},
		{
			ID:    menuIDTerminalPrefs,
			Label: a.tr("终端偏好设置...", "Terminal Preferences..."),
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
			ID:          menuIDCommandPalette,
			Label:       a.tr("命令面板…", "Command Palette..."),
			Accelerator: menuShortcut(goos, "Cmd+K", "Ctrl+Shift+K"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					a.toggleCommandPalette()
					a.syncAppMenu()
				})
			},
		},
		mygo.Separator(),
		{
			ID:          menuIDToggleSidebar,
			Label:       a.tr("显示侧边栏", "Show Sidebar"),
			Type:        mygo.MenuItemCheckbox,
			Checked:     a.sidebarVisible(),
			Accelerator: menuShortcut(goos, "Cmd+B", "Ctrl+Shift+B"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					a.toggleSidebar()
					a.syncAppMenu()
				})
			},
		},
		{
			Label: a.tr("语言 / Language", "Language / 语言"),
			Submenu: []*mygo.MenuItem{
				{
					ID:    menuIDLangZhCN,
					Label: "简体中文",
					Type:  mygo.MenuItemCheckbox,
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						a.runUI(func() { a.setLanguage(LangZhCN) })
					},
				},
				{
					ID:    menuIDLangEn,
					Label: "English",
					Type:  mygo.MenuItemCheckbox,
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						a.runUI(func() { a.setLanguage(LangEn) })
					},
				},
			},
		},
		mygo.Separator(),
		{
			ID:          menuIDPrevTab,
			Label:       a.tr("上一个会话", "Previous Session"),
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
			Label:       a.tr("下一个会话", "Next Session"),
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
			Label: a.tr("切换全屏", "Toggle Full Screen"),
			Role:  mygo.RoleToggleFullScreen,
		},
	}

	securityItems := []*mygo.MenuItem{
		{
			ID:    menuIDVaultExport,
			Label: a.tr("导出加密备份…", "Export Encrypted Backup..."),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() { a.openVaultDialog(vaultExport) })
			},
		},
		{
			ID:    menuIDVaultRestore,
			Label: a.tr("从加密备份恢复…", "Restore from Backup..."),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() { a.openVaultDialog(vaultRestore) })
			},
		},
		{
			ID:    menuIDVaultRotate,
			Label: a.tr("更换主密码…", "Change Master Password..."),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() { a.openVaultDialog(vaultRotate) })
			},
		},
		mygo.Separator(),
		{
			ID:    menuIDSSHKeys,
			Label: a.tr("SSH 密钥库…", "SSH Key Library..."),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(a.openSSHKeyEditor)
			},
		},
		{
			ID:          menuIDLockVault,
			Label:       a.tr("立即锁定凭证库", "Lock Vault"),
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
			Label: a.tr("命令守卫规则…", "Command Guard Rules..."),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) { a.runUI(func() { a.openGuardRules() }) },
		},
		{
			ID:    menuIDRecordToggle,
			Label: a.tr("录制当前会话", "Record Active Session"),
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
			Label:       a.tr("会话录像列表…", "Session Recordings..."),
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
			Label:       a.tr("安全审计日志…", "Audit Logs..."),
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
			Label: a.tr("关于 SSH-Guard", "About SSH-Guard"),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.runUI(func() {
					a.openAboutModal()
				})
			},
		},
		{
			ID:    menuIDHelpCheckUpdates,
			Label: a.tr("检查更新…", "Check for Updates..."),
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
					Label: a.tr("关于 SSH-Guard", "About SSH-Guard"),
					Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
						a.runUI(func() {
							a.openAboutModal()
						})
					},
				},
				{
					ID:    menuIDAppCheckUpdates,
					Label: a.tr("检查更新…", "Check for Updates..."),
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
		&mygo.MenuItem{Label: a.tr("会话", "Session"), Submenu: sessionItems},
		&mygo.MenuItem{Label: a.tr("编辑", "Edit"), Role: mygo.RoleEditMenu},
		&mygo.MenuItem{Label: a.tr("终端", "Terminal"), Submenu: terminalItems},
		&mygo.MenuItem{Label: a.tr("视图", "View"), Submenu: viewItems},
		&mygo.MenuItem{Label: a.tr("安全", "Security"), Submenu: securityItems},
	)

	if isDarwinGOOS(goos) {
		top = append(top, &mygo.MenuItem{Label: a.tr("窗口", "Window"), Role: mygo.RoleWindowMenu})
	} else {
		top = append(top, &mygo.MenuItem{Label: a.tr("帮助", "Help"), Submenu: helpItems})
	}
	return mygo.NewMenu(top)
}

func (a *App) canCloseSessions() bool {
	active := a.activeSessionTab()
	return a.unlocked && active != nil && !active.closing && !a.hasBlockingModal(active)
}

func (a *App) computeMenuState() menuState {
	active := a.activeSessionTab()
	unlocked := a.unlocked && !a.hasOtherBlockingModal(active)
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
		unlocked:        unlocked,
		canLock:         a.unlocked,
		canRestore:      !a.initialized && a.vaultDialog == nil,
		hasBastions:     unlocked && len(a.connectableBastions()) > 0,
		canClose:        a.canCloseSessions(),
		canFind:         a.canFindTerminal(active),
		canSnippets:     unlocked && !a.hasSecurityPromptOpen(active),
		canGenerate:     unlocked && !blocking && a.canUseTerminalAI(active),
		canDiagnose:     unlocked && !blocking && a.canDiagnose(active),
		canCompleteAI:   unlocked && !blocking && a.canCompleteCommand(active),
		canClear:        hasTabs && !blocking,
		canSplit:        unlocked && !blocking && a.canSplitActiveSSH(),
		canCyclePane:    unlocked && !blocking && active != nil && active.workspace != nil && active.workspace.root.count() >= 2,
		paneZoomed:      unlocked && a.isActivePaneZoomed(),
		syncInputOn:     unlocked && a.isSyncInputActive(),
		canCycleTab:     unlocked && !blocking && len(a.workspaceTabs()) >= 2,
		canForward:      unlocked && !blocking && active.supportsSSHChannels() && active.status == "connected",
		canSFTP:         unlocked && !blocking && active.supportsSSHChannels() && (active.status == "connected" || active.remoteFiles != nil),
		canReconnect:    canReconnect,
		sidebarVisible:  a.sidebarVisible(),
		canZoomIn:       unlocked && fontSize < MaxTerminalFontSize,
		canZoomOut:      unlocked && fontSize > MinTerminalFontSize,
		canResetZoom:    unlocked && fontSize != DefaultTerminalFontSize,
		canHighlight:    hasTabs && !blocking,
		highlightScheme: a.resolveTabHighlightScheme(active),
		canRecord:       canRecord,
		recordingOn:     recordingOn,
		canPalette:      a.canOpenPalette(),
		lang:            a.language(),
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
	setEnabled(menuIDQuickConnect, next.unlocked)
	setEnabled(menuIDImportConfig, next.unlocked)
	setEnabled(menuIDImportClient, next.unlocked)
	setEnabled(menuIDRunScript, next.canSnippets)
	setEnabled(menuIDTunnelManager, next.canSnippets)
	setEnabled(menuIDReconnect, next.canReconnect)
	setEnabled(menuIDCloseTab, next.canClose)
	setEnabled(menuIDCloseWorkspaceTab, next.canClose)
	setEnabled(menuIDCloseAllTabs, next.canClose)
	setEnabled(menuIDOpenDataDir, next.unlocked)

	setEnabled(menuIDTerminalFind, next.canFind)
	setEnabled(menuIDGenerateCommand, next.canGenerate)
	setEnabled(menuIDAIChat, next.canGenerate)
	setEnabled(menuIDAgent, next.canDiagnose)
	setEnabled(menuIDAIComplete, next.canCompleteAI)
	setEnabled(menuIDAISettings, next.unlocked)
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
	if it := a.appMenu.ItemByID(menuIDSyncInput); it != nil {
		it.SetEnabled(next.canCyclePane)
		it.SetChecked(next.canCyclePane && next.syncInputOn)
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

	setEnabled(menuIDCommandPalette, next.canPalette)
	if it := a.appMenu.ItemByID(menuIDToggleSidebar); it != nil {
		it.SetEnabled(next.unlocked)
		it.SetChecked(next.sidebarVisible)
	}
	if it := a.appMenu.ItemByID(menuIDLangZhCN); it != nil {
		it.SetEnabled(true)
		it.SetChecked(next.lang == LangZhCN)
	}
	if it := a.appMenu.ItemByID(menuIDLangEn); it != nil {
		it.SetEnabled(true)
		it.SetChecked(next.lang == LangEn)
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
