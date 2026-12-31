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
	if a.fileFocus && a.workspaceWidth >= 2*minTerminalWidth {
		return a.workspaceWidth / 2
	}
	// Keep the requested width across resizes, even if it cannot currently fit.
	return min(a.fileWidth, max(defaultFileWidth, a.workspaceWidth-minTerminalWidth))
}

// Always test with both preferred widths. Using actual visibility here would
// oscillate as the sidebar disappears and the freed space becomes available.
func (a *App) sidebarNeedsOverlay() bool {
	return a.fileFocus || (a.workspaceWidth > 0 && a.workspaceWidth-a.sidebarWidth-a.effectiveFileWidth() < minTerminalWidth)
}

func (a *App) sidebarVisible() bool {
	return !a.sidebarHidden && (!a.sidebarNeedsOverlay() || a.sidebarOverlay)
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
	a.sidebarHidden = a.sidebarVisible()
	switch {
	case a.sidebarOverlay:
		a.returnFromOverlay()
	case a.sidebarHidden:
		a.releaseHostSearchFocus()
	case a.sidebarNeedsOverlay():
		a.sidebarOverlay = true
		if tab := a.activeSessionTab(); tab != nil && tab.remoteFiles.keyboardFocused() {
			a.overlayReturn = tab.remoteFiles
			tab.remoteFiles.releaseKeyboardFocus()
		}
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
	body := ui.Box(c.Key("workspace-layout")).Fill().Background(colCanvasBg)
	body.ObserveInput(func(ev ui.InputEvent) {
		switch ev.Kind {
		case ui.InputPointerDown:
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
				if !a.sidebarResizing {
					a.saveUIPrefs()
				}
			})
			return
		}
		a.renderWorkspaceBody(c)
		if a.sidebarOverlay {
			overlay := ui.Box(c.Key("sidebar-overlay")).Absolute().Top(0).Bottom(0).Left(0).Focusable().FocusRing(false).
				Width(a.sidebarWidth).ZIndex(2).Background(colSidebarBg).BorderWidth(0, 1, 0, 0).BorderColor(colDivider)
			if overlay.PressedOutside() {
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
	available := a.workspaceWidth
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
		a.fileWidth = min(max(available-terminalWidth-1, 280), max(defaultFileWidth, a.workspaceWidth-minTerminalWidth))
	})
}
