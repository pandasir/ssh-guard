package desktopui

import (
	"os"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

type termViewKey struct {
	id  int
	gen uint64
}

func renderBackendLabel() string {
	if os.Getenv("MYGO_GPU") == "0" {
		return "Ghostty CPU"
	}
	return "Ghostty GPU"
}

func statusDotColor(c *ui.Context, status string) ui.Color {
	palette := colors(c)
	switch status {
	case "connected":
		return palette.Success
	case "connecting":
		return palette.Warn
	case "error":
		return palette.DangerDot
	default:
		return palette.TextDim
	}
}

func (a *App) renderWorkspaceBody(c *ui.Context) {
	active := a.activeSessionTab()
	ui.Column(c.Key("workspace-body")).Fill().Background(colors(c).CanvasBg).Children(func() {
		if active == nil {
			a.renderEmptyWorkspace(c)
		} else if a.fileWorkspace && a.hasFileDrawer() && a.monitor == nil {
			a.renderFileWorkspace(c, active)
		} else if active.kind == tabKindSSH && (active.remoteFiles != nil || a.monitor != nil) {
			a.renderTerminalAndFiles(c, active)
		} else {
			a.renderTerminalLayout(c, active)
		}
	})
}

func (a *App) bindWorkspaceShortcuts(c *ui.Context, active *SessionTab) {
	if !a.unlocked {
		return
	}
	mac := a.isDarwin()
	// A native menu accelerator is dispatched before the window gets its key.
	// Register only the additional shortcuts in windows with an installed menu.
	menuInstalled := a.appMenu != nil && a.win != nil
	if !mac && a.canFindTerminal(active) {
		c.OnWindowShortcut(ui.Ctrl, ui.KeyF, a.openTerminalFind)
	}
	if !a.hasOtherBlockingModal(active) && active != nil {
		mods := ui.Ctrl | ui.Alt
		if mac {
			mods = ui.Super
		}
		for index, key := range []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9} {
			c.OnWindowShortcut(mods, key, func() { a.switchWorkspaceTabByIndex(index) })
		}
	}
	if menuInstalled {
		return
	}
	// Also support embedded workspaces without an application menu.
	primary, shifted := ui.Ctrl|ui.Shift, ui.Ctrl|ui.Shift
	splitDown, closeGroup := ui.Ctrl|ui.Alt, ui.Ctrl|ui.Alt|ui.Shift
	cycle := ui.Ctrl | ui.Alt
	prev, next := ui.KeyPageUp, ui.KeyPageDown
	if mac {
		primary, shifted = ui.Super, ui.Super|ui.Shift
		splitDown, closeGroup = shifted, shifted
		cycle = ui.Super | ui.Alt
		prev, next = ui.KeyBracketLeft, ui.KeyBracketRight
	}
	if a.canOpenPalette() {
		c.OnWindowShortcut(primary, ui.KeyK, a.toggleCommandPalette)
	}
	if a.canFindTerminal(active) {
		c.OnWindowShortcut(primary, ui.KeyF, a.openTerminalFind)
	}
	if a.hasOtherBlockingModal(active) {
		return
	}
	c.OnWindowShortcut(primary, ui.KeyB, a.toggleSidebar)
	c.OnWindowShortcut(primary, ui.KeyT, a.openLocalTerminal)
	c.OnWindowShortcut(shifted, ui.KeyO, func() { a.openQuickConnection(0, "") })
	c.OnWindowShortcut(shifted, ui.KeyP, a.openSnippetPanel)
	if a.canCloseSessions() {
		c.OnWindowShortcut(primary, ui.KeyW, a.closeActivePane)
		c.OnWindowShortcut(closeGroup, ui.KeyW, a.closeActiveTab)
	}
	if active == nil || a.hasBlockingModal(active) {
		return
	}
	if a.canUseTerminalAI(active) {
		mods := ui.Ctrl | ui.Alt
		if mac {
			mods = ui.Super
		}
		c.OnWindowShortcut(mods, ui.KeyI, a.generateCommand)
	}
	c.OnWindowShortcut(shifted, ui.KeyH, a.toggleActiveTabHighlight)
	c.OnWindowShortcut(shifted, prev, func() { a.cycleWorkspaceTab(-1) })
	c.OnWindowShortcut(shifted, next, func() { a.cycleWorkspaceTab(1) })
	if a.canToggleSyncInput() {
		c.OnWindowShortcut(shifted, ui.KeyI, a.toggleWorkspaceSyncInput)
		c.OnWindowShortcut(cycle, ui.KeyLeft, func() { a.cycleWorkspacePane(-1) })
		c.OnWindowShortcut(cycle, ui.KeyRight, func() { a.cycleWorkspacePane(1) })
		c.OnWindowShortcut(shifted, ui.KeyEnter, a.toggleWorkspacePaneZoom)
	}
	if a.canSplitActiveSSH() {
		c.OnWindowShortcut(primary, ui.KeyD, func() { a.splitTerminalPane(active, active.host.ID, false) })
		c.OnWindowShortcut(splitDown, ui.KeyD, func() { a.splitTerminalPane(active, active.host.ID, true) })
	}
}

func (a *App) isInactiveSplitPane(pane *SessionTab) bool {
	if pane == nil || pane.workspace == nil {
		return false
	}
	if pane.workspace.root.count() < 2 || pane.workspace.zoomed != nil || pane.workspace.syncInput.Load() {
		return false
	}
	return pane != a.activeSessionTab()
}

func (a *App) inactivePaneDimColor() ui.Color {
	if a.lightTerminal() {
		return ui.RGBA(0, 0, 0, 0.12)
	}
	return ui.RGBA(0, 0, 0, 0.18)
}

func (a *App) renderTerminalPane(c *ui.Context, active *SessionTab) {
	if active == nil || active.term == nil {
		ui.Box(c).Fill().Background(colors(c).CanvasBg)
		return
	}
	box := ui.Box(c).Grow(1).Fill().ObserveInput(func(ev ui.InputEvent) {
		if ev.Kind != ui.InputPointerDown {
			return
		}
		a.releaseHostSearchFocus()
		if active.remoteFiles != nil {
			active.remoteFiles.releaseKeyboardFocus()
		}
		if active != a.activeSessionTab() {
			a.focusTerminalPane(active)
		}
	})
	if active.workspace != nil && active.workspace.syncInput.Load() && active.conn != nil && active.conn.liveSession() != nil {
		box.Border(1.5, colors(c).Warn)
	}
	if a.isInactiveSplitPane(active) {
		dimColor := a.inactivePaneDimColor()
		box.DrawOver(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, dimColor, 0)
		})
	}
	box.Children(func() {
		tv := terminal.View(c.Key(termViewKey{id: active.id, gen: active.localGen}), active.term).Fill()
		if chat := a.aiChat; chat != nil && chat.pane == active {
			chat.terminalFocused = tv.Focused() && !chat.focus
		}
		if tv.Focused() && active != a.activeSessionTab() && a.terminalFocus == nil && a.terminalShouldAutoFocus(a.activeSessionTab()) {
			a.focusTerminalPane(active)
			c.After(time.Millisecond)
		}
		if active == a.activeSessionTab() && a.terminalShouldAutoFocus(active) {
			tv.AutoFocus()
			if a.terminalFocus == active.term {
				tv.Focus()
				a.terminalFocus = nil
			}
		}
		if find := a.terminalFind; find != nil && find.tab == active {
			a.renderTerminalFind(c, find)
		}
		if active == a.activeSessionTab() {
			a.renderSnippetDraft(c, active)
			a.renderCompletion(c, active)
			a.renderFailedCommand(c, active, tv.Bounds())
			if a.aiTerminal != nil {
				a.renderTerminalAI(c, tv.Bounds())
			}
		}
	})
}

func (a *App) hasBlockingModal(active *SessionTab) bool {
	return a.terminalFind != nil || a.hasOtherBlockingModal(active)
}

func (a *App) hasOtherBlockingModal(active *SessionTab) bool {
	return a.commandPalette != nil || a.hasBlockingDialog(active)
}

func (a *App) hasBlockingDialog(active *SessionTab) bool {
	if a.aiTerminal != nil || a.aiSettings != nil || a.aiFailure != nil || a.fleet != nil || a.hostMemory != nil || a.observation != nil {
		return true
	}
	if a.tmux != nil || a.tunnelManager != nil {
		return true
	}
	if a.history.dialog != nil || a.transfersOpen || a.jumpEditor != nil || a.jumpServerAuthPrompt() != nil {
		return true
	}
	if a.hostOpen || a.quickJump.open || a.workspaceDialog != nil || a.splitPicker.open || a.routeDiag != nil || a.deleteAsk || a.closeAllAsk || a.tofuOpen || a.auditOpen || a.recordingsOpen || a.replayOpen || a.aboutOpen {
		return true
	}
	if a.vaultDialog != nil || a.auditExport != nil || a.recordingExport != nil || a.recordingRetention != nil || a.recordingCleanup != nil || a.guardRules != nil || a.hostLabels.open || a.hostImport != nil || a.sshKeyEditor != nil || a.forwardPanel != nil || a.snippets != nil || a.termPrefsModal != nil || a.highlightModal != nil || a.pastePreview != nil || a.openURLModal != nil {
		return true
	}
	if active != nil && active.authPrompt != nil {
		return true
	}
	if active != nil && active.guardPrompt != nil {
		return true
	}
	return active != nil && active.remoteFiles != nil && active.remoteFiles.blocksWorkspace()
}

func (a *App) terminalShouldAutoFocus(active *SessionTab) bool {
	if a.hasBlockingModal(active) || a.sidebarOverlay || a.aiChat != nil && !a.aiChat.terminalFocused && a.terminalFocus == nil {
		return false
	}
	if active != nil && active.remoteFiles.hasActiveInput() {
		return false
	}
	// A tab shortcut can move focus while the pinned search field still
	// reports the previous frame's focus. Only an explicit request wins.
	return !a.sidebarControlsFocused() || (active != nil && active.term != nil && a.terminalFocus == active.term)
}

func (a *App) renderEmptyWorkspace(c *ui.Context) {
	ui.Column(c.Key("empty-workspace")).Grow(1).FillWidth().Center().Gap(10).Children(func() {
		if len(a.workspaces) > 0 {
			subtleButton(c, a.tr("恢复工作区", "Restore Workspace"), 8, 16).MinWidth(176).OnClick(a.openWorkspaces)
		}
		if len(a.hosts) == 0 {
			glowPrimaryButton(c, a.tr("添加主机", "Add Host"), 8, 16).MinWidth(176).OnClick(a.openAddHostModal)
			subtleButton(c, a.tr("导入 OpenSSH 配置", "Import OpenSSH Config"), 8, 16).MinWidth(176).OnClick(a.openHostImport)
			return
		}
		glowPrimaryButton(c, a.tr("连接主机", "Connect to Host"), 8, 16).MinWidth(176).OnClick(a.showHostInventory)
		subtleButton(c, a.tr("本地终端", "Local Terminal"), 8, 16).MinWidth(176).OnClick(a.openLocalTerminal)
	})
}
