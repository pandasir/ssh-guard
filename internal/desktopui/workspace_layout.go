package desktopui

import "github.com/egoist/mygo/ui"

const (
	defaultSidebarWidth float32 = 212
	minSidebarWidth     float32 = 180
	maxSidebarWidth     float32 = 320
	defaultFileWidth    float32 = 320
	minTerminalWidth    float32 = 640
)

func (a *App) resetWorkspaceView() {
	a.aiEnabled = false
	a.stopMonitor()
	a.history.clear()
	a.transfersOpen = false
	a.workspaces = nil
	a.workspaceDialog = nil
	a.sidebar = sidebarState{}
	a.collapsedGroups = nil
	a.dismissSidebarOverlay()
	a.sidebarDocked = false
	a.sidebarResizing = false
	a.fileFocus = false
	a.fileWorkspace = false
	a.fileWorkspaceHeight = 0
	a.fileWidth = 0
	a.commandPalette = nil
	a.terminalFocus = nil
	a.hostQuery = ""
}

func (a *App) hasFileDrawer() bool {
	tab := a.activeSessionTab()
	return tab != nil && tab.kind == tabKindSSH && tab.remoteFiles != nil
}

func (a *App) effectiveFileWidth() float32 {
	if !a.hasFileDrawer() && a.monitor == nil {
		return 0
	}
	available := a.workspaceWidth - workspaceRailWidth
	if a.fileFocus && a.workspaceWidth >= 2*minTerminalWidth {
		return available / 2
	}
	// Keep the requested width across resizes, even if it cannot currently fit.
	return min(a.fileWidth, max(defaultFileWidth, available-minTerminalWidth))
}

// Always test with both preferred widths. Using actual visibility here would
// oscillate as the sidebar disappears and the freed space becomes available.
func (a *App) sidebarNeedsOverlay() bool {
	if a.fileFocus || (a.fileWorkspace && a.hasFileDrawer()) {
		return true
	}
	return a.workspaceWidth > 0 && a.workspaceWidth-workspaceRailWidth-a.sidebarWidth-a.effectiveFileWidth() < minTerminalWidth
}

func (a *App) sidebarVisible() bool {
	if a.sidebarOverlay {
		return true
	}
	// Show the inventory until the first connection. A manual choice always wins.
	if a.autoHideSidebar && a.activeSessionTab() != nil {
		return false
	}
	return !a.sidebarHidden && !a.sidebarNeedsOverlay()
}

func (a *App) dismissSidebarOverlay() {
	a.sidebarOverlay = false
	a.overlayReturn = nil
}

func (a *App) returnFromOverlay() {
	panel := a.overlayReturn
	a.dismissSidebarOverlay()
	a.releaseHostSearchFocus()
	if tab := a.activeSessionTab(); tab != nil {
		if panel != nil && panel == tab.remoteFiles {
			panel.requestListFocus()
		} else {
			a.terminalFocus = tab.term
		}
	}
}

func (a *App) toggleSidebar() {
	if !a.unlocked || a.hasOtherBlockingModal(a.activeSessionTab()) {
		return
	}
	a.touchActivity()
	// Opening a temporary inventory over a narrow workspace must not pin it
	// when the file panel closes or the window grows again.
	if !a.sidebarOverlay && a.sidebarNeedsOverlay() {
		a.sidebarOverlay = true
		if tab := a.activeSessionTab(); tab != nil && tab.remoteFiles.keyboardFocused() {
			a.overlayReturn = tab.remoteFiles
			tab.remoteFiles.releaseKeyboardFocus()
		}
		return
	}
	a.sidebarHidden = a.sidebarVisible()
	a.autoHideSidebar = false
	if a.sidebarOverlay {
		a.returnFromOverlay()
	} else if a.sidebarHidden {
		a.releaseHostSearchFocus()
	}
	a.saveUIPrefs()
}

func (a *App) toggleFileFocus() {
	if !a.hasFileDrawer() || a.workspaceWidth < 2*minTerminalWidth {
		return
	}
	a.touchActivity()
	a.fileFocus = !a.fileFocus
	a.dismissSidebarOverlay()
}

func (a *App) renderWorkspace(c *ui.Context) {
	a.workspaceWidth, _ = c.Size()
	if a.sidebarWidth == 0 {
		a.sidebarWidth = defaultSidebarWidth
	}
	if a.fileWidth == 0 {
		a.fileWidth = defaultFileWidth
	}
	if !a.hasFileDrawer() || a.workspaceWidth < 2*minTerminalWidth {
		a.fileFocus = false
	}
	if !a.sidebarNeedsOverlay() {
		a.dismissSidebarOverlay()
	}
	if !a.sidebarVisible() {
		a.releaseHostSearchFocus()
	}
	// Moving between two and three columns reparents the file controls.
	// Restore their focus only if the user was still working in the drawer.
	docked := a.sidebarVisible() && !a.sidebarOverlay
	if a.sidebarDocked != docked {
		a.sidebarDocked = docked
		if tab := a.activeSessionTab(); tab != nil && tab.remoteFiles.keyboardFocused() && !a.hasBlockingModal(tab) {
			tab.remoteFiles.requestListFocus()
		}
	}
	active := a.activeSessionTab()
	a.checkAgentViews(c)
	a.resumeMemoryDraft(active)
	if d := a.aiChat; d != nil && (!a.chatCurrent(d) || a.hasBlockingDialog(active) && a.observation == nil && (a.hostMemory == nil || a.hostMemory.pane != d.pane) || a.terminalFind != nil) {
		a.closeAIChat()
	}
	if d := a.aiTerminal; d != nil && !a.currentAI(d) {
		a.closeTerminalAI()
	}
	if a.terminalFind != nil && (active != a.terminalFind.tab || active.term != a.terminalFind.term) {
		a.closeTerminalFind()
	}
	a.bindWorkspaceShortcuts(c, active)
	ui.Column(c.Key("workspace-layout")).Fill().Background(colors(c).CanvasBg).Children(func() {
		a.renderToolbar(c, active)
		ui.Row(c.Key("workspace-main")).Grow(1).Basis(0).MinHeight(0).FillWidth().Children(func() {
			a.renderWorkspaceRail(c, active)
			a.renderWorkspacePanels(c)
			if a.aiChat != nil {
				a.renderAIChat(c)
			}
		})
	})
}

func (a *App) renderWorkspacePanels(c *ui.Context) {
	body := ui.Box(c.Key("workspace-panels")).Grow(1).Basis(0).MinWidth(0).FillHeight()
	body.ObserveInput(func(ev ui.InputEvent) {
		switch ev.Kind {
		case ui.InputPointerDown:
			// Pointer coordinates are relative to the panels, past the rail.
			a.sidebarResizing = a.sidebarDocked && ev.X >= a.sidebarWidth-3 && ev.X <= a.sidebarWidth+4
		case ui.InputPointerUp:
			if a.sidebarResizing {
				a.sidebarResizing = false
				a.saveUIPrefs()
			}
		}
	})
	body.Children(func() {
		if a.sidebarDocked {
			width := a.sidebarWidth
			ui.Split(c.Key("sidebar-split"), &width, func() {
				a.renderSidebar(c)
			}, func() {
				a.renderWorkspaceBody(c)
			}).Fill().SplitReset(defaultSidebarWidth).OnChange(func() {
				a.sidebarWidth = min(max(width, minSidebarWidth), maxSidebarWidth)
				a.autoHideSidebar = false
				if !a.sidebarResizing {
					a.saveUIPrefs()
				}
			})
			return
		}
		a.renderWorkspaceBody(c)
		if a.sidebarOverlay {
			overlay := ui.Box(c.Key("sidebar-overlay")).Absolute().Top(0).Bottom(0).Left(0).Focusable().FocusRing(false).
				Width(a.sidebarWidth).ZIndex(2).Background(colors(c).SidebarBg).BorderWidth(0, 1, 0, 0).BorderColor(colors(c).Divider)
			if !a.sidebar.togglePressed && overlay.PressedOutside() {
				a.dismissSidebarOverlay()
				return
			}
			if !overlay.FocusWithin() && !a.hasBlockingModal(a.activeSessionTab()) {
				overlay.Focus()
			}
			overlay.OnShortcut(0, ui.KeyEscape, a.returnFromOverlay).Children(func() { a.renderSidebar(c) })
		}
	})
}

func (a *App) renderTerminalAndFiles(c *ui.Context, active *SessionTab) {
	// Split reserves a one-point divider after its first child.
	available := a.workspaceWidth - workspaceRailWidth
	if a.sidebarDocked {
		available -= a.sidebarWidth + 1
	}
	terminalWidth := available - a.effectiveFileWidth() - 1
	ui.Split(c.Key("workspace-sftp-split"), &terminalWidth, func() {
		a.renderTerminalLayout(c, active)
	}, func() {
		if a.monitor != nil {
			a.renderMonitor(c)
		} else {
			a.renderRemoteFiles(c, active)
		}
	}).Grow(1).FillWidth().SplitReset(available - defaultFileWidth - 1).OnChange(func() {
		a.fileFocus = false
		a.fileWidth = min(max(available-terminalWidth-1, 280), max(defaultFileWidth, a.workspaceWidth-workspaceRailWidth-minTerminalWidth))
	})
}
