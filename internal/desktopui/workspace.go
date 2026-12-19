package desktopui

import (
	"os"
	"strconv"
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

func statusDotColor(status string) ui.Color {
	switch status {
	case "connected":
		return colSuccess
	case "connecting":
		return colWarn
	case "error":
		return colDangerDot
	default:
		return colTextDim
	}
}

func (a *App) renderWorkspace(c *ui.Context) {
	active := a.activeSessionTab()
	if a.terminalFind != nil && (active != a.terminalFind.tab || active.term != a.terminalFind.term) {
		a.closeTerminalFind()
	}
	if a.canFindTerminal(active) {
		mod := ui.Ctrl
		if a.isDarwin() {
			mod = ui.Super
		}
		c.OnWindowShortcut(mod, ui.KeyF, a.openTerminalFind)
	}
	if a.unlocked && !a.hasSecurityPromptOpen(active) {
		palMod := ui.Ctrl | ui.Shift
		if a.isDarwin() {
			palMod = ui.Super
		}
		c.OnWindowShortcut(palMod, ui.KeyK, a.toggleCommandPalette)
	}
	if a.unlocked && !a.hasOtherBlockingModal(active) {
		mod := ui.Ctrl | ui.Shift
		if a.isDarwin() {
			mod = ui.Super | ui.Shift
		}
		c.OnWindowShortcut(mod, ui.KeyP, a.openSnippetPanel)
		if a.canToggleSyncInput() {
			c.OnWindowShortcut(mod, ui.KeyI, a.toggleWorkspaceSyncInput)
		}
		if a.canSplitActiveSSH() {
			if a.isDarwin() {
				c.OnWindowShortcut(ui.Super, ui.KeyD, func() {
					if cur := a.activeSessionTab(); cur != nil {
						a.splitTerminalPane(cur, cur.host.ID, false)
					}
				})
				c.OnWindowShortcut(ui.Super|ui.Shift, ui.KeyD, func() {
					if cur := a.activeSessionTab(); cur != nil {
						a.splitTerminalPane(cur, cur.host.ID, true)
					}
				})
			} else {
				c.OnWindowShortcut(ui.Ctrl|ui.Shift, ui.KeyD, func() {
					if cur := a.activeSessionTab(); cur != nil {
						a.splitTerminalPane(cur, cur.host.ID, false)
					}
				})
				c.OnWindowShortcut(ui.Ctrl|ui.Alt, ui.KeyD, func() {
					if cur := a.activeSessionTab(); cur != nil {
						a.splitTerminalPane(cur, cur.host.ID, true)
					}
				})
			}
		}
		if active != nil && active.workspace != nil && active.workspace.root.count() >= 2 {
			cycleMod := ui.Ctrl | ui.Alt
			if a.isDarwin() {
				cycleMod = ui.Super | ui.Alt
			}
			c.OnWindowShortcut(cycleMod, ui.KeyLeft, func() { a.cycleWorkspacePane(-1) })
			c.OnWindowShortcut(cycleMod, ui.KeyRight, func() { a.cycleWorkspacePane(1) })
			zoomMod := ui.Ctrl | ui.Shift
			if a.isDarwin() {
				zoomMod = ui.Super | ui.Shift
			}
			c.OnWindowShortcut(zoomMod, ui.KeyEnter, a.toggleWorkspacePaneZoom)
		}
		if len(a.tabs) > 0 {
			hlMod := ui.Ctrl | ui.Shift
			if a.isDarwin() {
				hlMod = ui.Super | ui.Shift
			}
			c.OnWindowShortcut(hlMod, ui.KeyH, a.toggleActiveTabHighlight)
			if a.isDarwin() {
				c.OnWindowShortcut(ui.Super, ui.KeyW, a.closeActivePane)
				c.OnWindowShortcut(ui.Super|ui.Shift, ui.KeyW, a.closeActiveTab)
				for idx, key := range []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9} {
					targetIdx := idx
					c.OnWindowShortcut(ui.Super, key, func() { a.switchWorkspaceTabByIndex(targetIdx) })
				}
				c.OnWindowShortcut(ui.Super|ui.Shift, ui.KeyBracketLeft, func() { a.cycleWorkspaceTab(-1) })
				c.OnWindowShortcut(ui.Super|ui.Shift, ui.KeyBracketRight, func() { a.cycleWorkspaceTab(1) })
			} else {
				c.OnWindowShortcut(ui.Ctrl|ui.Shift, ui.KeyW, a.closeActivePane)
				c.OnWindowShortcut(ui.Ctrl|ui.Alt|ui.Shift, ui.KeyW, a.closeActiveTab)
				for idx, key := range []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9} {
					targetIdx := idx
					c.OnWindowShortcut(ui.Ctrl|ui.Alt, key, func() { a.switchWorkspaceTabByIndex(targetIdx) })
				}
				c.OnWindowShortcut(ui.Ctrl|ui.Shift, ui.KeyPageUp, func() { a.cycleWorkspaceTab(-1) })
				c.OnWindowShortcut(ui.Ctrl|ui.Shift, ui.KeyPageDown, func() { a.cycleWorkspaceTab(1) })
			}
		}
	}

	ui.Column(c).Grow(1).FillHeight().Background(colCanvasBg).Children(func() {
		// Top session status bar
		ui.Row(c).Height(48).Padding(0, 20).Justify(ui.SpaceBetween).AlignItems(ui.Center).
			Background(colTopBarBg).BorderWidth(0, 0, 1, 0).BorderColor(colDivider).
			Children(func() {
				status := "idle"
				label := a.tr("未连接", "Disconnected")
				if active != nil {
					status = active.status
					label = active.statusText
				}
				ui.Row(c).Gap(9).AlignItems(ui.Center).Children(func() {
					dot := ui.Box(c).Size(8, 8).Radius(999).Background(statusDotColor(status))
					if status == "connected" {
						dot.Shadow(0, 0, 8, 0, ui.RGBA(52, 211, 153, 0.55))
					}
					ui.Text(c, label).FontSize(13).TextColor(colTextSecondary).SingleLine()
				})

				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					a.renderSplitMenu(c, active)
					if a.canToggleSyncInput() {
						syncOn := a.isSyncInputActive()
						syncTip := a.tr("同步输入到当前标签全部窗格 (Ctrl+Shift+I)", "Broadcast input to all panes in this tab (Ctrl+Shift+I)")
						if a.isDarwin() {
							syncTip = a.tr("同步输入到当前标签全部窗格 (⌘⇧I)", "Broadcast input to all panes in this tab (⌘⇧I)")
						}
						syncLabel := a.tr("同步输入", "Sync Input")
						if syncOn {
							syncLabel = a.trf("● 同步输入 (%d)", "● Sync (%d)", a.syncInputPaneCount())
						}
						btn := subtleButton(c.Key("workspace-sync-input"), syncLabel, 5, 8).Tooltip(syncTip)
						if syncOn {
							btn.Background(colWarnBg).Border(1, colWarnBorder)
						}
						if btn.Clicked() {
							a.toggleWorkspaceSyncInput()
						}
					}
					if active != nil {
						if subtleButton(c.Key("workspace-snippets"), a.tr("命令片段", "Snippets"), 5, 8).Clicked() {
							a.openSnippetPanel()
						}
					}
					if active != nil && active.hardwareWaiting && active.status == "connecting" {
						if subtleButton(c, a.tr("取消硬件签名", "Cancel Signing"), 5, 10).Clicked() {
							active.hardwareWaiting = false
							if active.dialCancel != nil {
								active.dialCancel()
							}
							active.status = "idle"
							active.statusText = a.tr("硬件签名已取消", "Hardware signing canceled")
						}
					}
					if active != nil && active.autoReconnecting {
						if subtleButton(c.Key("topbar-cancel-reconnect"), a.tr("取消重连", "Cancel Reconnect"), 5, 10).Clicked() {
							a.cancelAutoReconnectByUser(active)
						}
					}
					if len(a.bastionHosts()) > 0 {
						if subtleButton(c.Key("topbar-quick-jump"), a.tr("跳板临时直连", "Quick Jump"), 5, 10).Clicked() {
							a.openQuickJumpModal(0)
						}
					}
					if active != nil && active.ephemeral {
						if subtleButton(c.Key("topbar-save-ephemeral"), a.tr("保存为主机", "Save Host"), 5, 10).Clicked() {
							a.openSaveEphemeralHostModal(active)
						}
					}
					if active != nil && active.kind == tabKindSSH && (active.status == "idle" || active.status == "error") {
						if subtleButton(c, a.tr("重连", "Reconnect"), 5, 11).Clicked() {
							a.reconnectTab(active)
						}
					}
					if active != nil && active.kind == tabKindLocal && (active.status == "idle" || active.status == "error") {
						if subtleButton(c, a.tr("重启终端", "Restart"), 5, 11).Clicked() {
							a.restartLocalTerminal(active)
						}
					}
					if active != nil && active.kind == tabKindSSH && (active.status == "connected" || active.remoteFiles != nil) {
						if live := recordingSession(active); live != nil && live.RecordingPaused() {
							if subtleButton(c, a.tr("录制已暂停", "Paused"), 5, 11).
								Label(a.tr("录制已暂停，点击恢复", "Recording paused, click to resume")).
								Tooltip(a.tr("本会话的终端输出当前不写入录像", "Terminal output is not being recorded")).Clicked() {
								a.toggleActiveRecording()
							}
						}
						if active.status == "connected" {
							fwdLabel := a.tr("端口转发", "Forwards")
							fwdCount := 0
							if active.conn != nil {
								fwdCount = active.conn.liveSession().ActiveForwardCount()
							}
							if fwdCount > 0 {
								fwdLabel = a.trf("● 端口转发 (%d)", "● Forwards (%d)", fwdCount)
							}
							if subtleButton(c, fwdLabel, 5, 11).Label(a.tr("端口转发", "Forwards")).Clicked() {
								a.openForwardPanel(active)
							}
						}
						label := a.tr("远程文件", "SFTP")
						if active.remoteFiles != nil {
							label = a.tr("关闭文件面板", "Close SFTP")
						}
						if subtleButton(c, label, 5, 11).Clicked() {
							a.toggleRemoteFiles(active)
						}
					}
					if active != nil {
						actionLabel := a.tr("断开连接", "Disconnect")
						if active.kind == tabKindLocal {
							actionLabel = a.tr("关闭终端", "Close")
						}
						if subtleButton(c, actionLabel, 5, 11).Clicked() {
							a.touchActivity()
							a.closeTabByID(active.id)
						}
					}
				})
			})

		// Multi-tab session strip
		if len(a.tabs) > 0 {
			counts := make(map[string]int)
			ui.ScrollHorizontal(c.Key("session-tabs")).Height(42).Padding(6, 12).
				Background(colTabStripBg).BorderWidth(0, 0, 1, 0).BorderColor(colDivider).
				Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						for _, tab := range a.tabs {
							tabID, selected := tab.id, tab
							if group := tab.workspace; group != nil {
								if tab != group.root.firstPane() {
									continue
								}
								tabID, selected = group.id, group.active
							}
							key := tab.countKey()
							counts[key]++
							seen := counts[key]
							tabLabel := tab.stripLabel(seen)
							if selected.authPrompt != nil {
								tabLabel += a.tr(" · 待认证", " · Auth")
							}
							isCur := selected == active
							bg := colCardBg
							border := colBorder
							txtColor := colTextMuted
							if isCur {
								bg = ui.Hex("#152033")
								border = ui.RGBA(59, 130, 246, 0.55)
								txtColor = colTextPrimary
							}
							switch a.hostEnvSeverity(selected) {
							case envProd:
								border = colDangerBorder
							case envStaging:
								border = colWarnBorder
							}
							row := ui.Row(c.Key(tabID)).Padding(4, 9).Gap(6).Radius(7).AlignItems(ui.Center).
								Background(bg).Border(1, border)
							if isCur {
								row.Shadow(0, 2, 10, 0, ui.RGBA(37, 99, 235, 0.18))
							}
							row.Children(func() {
								ui.ButtonBase(c).Label(a.tr("切换会话 ", "Switch to ") + tabLabel).Cursor(ui.CursorPointer).OnClick(func() {
									a.touchActivity()
									a.focusTerminalPane(selected)
								}).Children(func() {
									ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
										ui.Box(c).Size(7, 7).Radius(999).Background(statusDotColor(selected.status))
										ui.Text(c, tabLabel).FontSize(12).TextColor(txtColor).SingleLine()
										if selected.notifyState != "" && !isCur {
											dotCol := colAccentLight
											dotTip := a.tr("后台有新提醒", "New background notification")
											switch selected.notifyState {
											case "ok":
												dotCol = colSuccess
												dotTip = a.tr("后台长任务已完成", "Background command completed")
											case "err":
												dotCol = colDangerDot
												dotTip = a.tr("后台长任务以非零状态退出", "Background command exited non-zero")
											}
											ui.Box(c).Size(6, 6).Radius(999).Background(dotCol).Tooltip(dotTip)
										}
									})
								})
								closeBtn := ui.ButtonBase(c).Label(a.tr("关闭会话 ", "Close session ")+strconv.Itoa(tabID)).Padding(0, 4).Radius(4).Cursor(ui.CursorPointer)
								closeFg := colTextDim
								if closeBtn.Hovered() {
									closeBtn.Background(ui.RGBA(148, 163, 184, 0.14))
									closeFg = colTextPrimary
								}
								closeBtn.OnClick(func() {
									a.touchActivity()
									a.closeWorkspaceTab(selected)
								}).Children(func() {
									ui.Text(c, "×").FontSize(13).TextColor(closeFg)
								})
							})
						}
						addLocal := ui.ButtonBase(c.Key("tabbar-new-local")).Label(a.tr("新建本地终端", "New Local Terminal")).Padding(4, 10).Radius(7).
							Background(colCardBg).Border(1, colBorder).Cursor(ui.CursorPointer)
						addFg := colTextSecondary
						if addLocal.Hovered() {
							addLocal.Background(colSurfaceBtnHover).Border(1, colBorderStrong)
							addFg = colTextPrimary
						}
						addLocal.OnClick(func() {
							a.openLocalTerminal()
						}).Children(func() {
							ui.Text(c, a.tr("+ 终端", "+ Shell")).FontSize(12).TextColor(addFg).SingleLine()
						})
					})
				})
		}

		// Native Ghostty terminal pane (intentionally omits the Web edition's left gutter).
		if active == nil {
			a.renderEmptyWorkspaceHero(c)
		} else if active.kind == tabKindSSH && active.remoteFiles != nil {
			if a.sftpSplitPct <= 0 {
				a.sftpSplitPct = defaultSFTPSplitPct
			} else if a.sftpSplitPct < 20 {
				a.sftpSplitPct = 20
			} else if a.sftpSplitPct > 85 {
				a.sftpSplitPct = 85
			}
			ui.SplitPercent(c.Key("workspace-sftp-split"), &a.sftpSplitPct, func() {
				a.renderTerminalLayout(c, active)
			}, func() {
				a.renderRemoteFiles(c, active)
			}).Grow(1).FillWidth().SplitReset(defaultSFTPSplitPct)
		} else {
			a.renderTerminalLayout(c, active)
		}
	})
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
	if a.termPrefs.ColorScheme == "light" {
		return ui.RGBA(0, 0, 0, 0.12)
	}
	return ui.RGBA(0, 0, 0, 0.24)
}

func (a *App) renderTerminalPane(c *ui.Context, active *SessionTab) {
	if active == nil || active.term == nil {
		a.renderEmptyWorkspaceHero(c)
		return
	}
	box := ui.Box(c).Grow(1).Fill().Padding(6).Background(colCanvasBg).ObserveInput(func(ev ui.InputEvent) {
		if ev.Kind == ui.InputPointerDown && active != a.activeSessionTab() {
			a.activatePane(active)
		}
	})
	if active.workspace != nil && active.workspace.root.count() >= 2 && active.workspace.syncInput.Load() {
		box.Border(1.5, colWarn)
	}
	if a.isInactiveSplitPane(active) {
		dimColor := a.inactivePaneDimColor()
		box.DrawOver(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, dimColor, 0)
		})
	}
	box.Children(func() {
		tv := terminal.View(c.Key(termViewKey{id: active.id, gen: active.localGen}), active.term).Fill()
		if tv.Focused() && active != a.activeSessionTab() && a.terminalFocus == nil && !a.hasOtherBlockingModal(a.activeSessionTab()) {
			a.activatePane(active)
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
		}
	})
}

func (a *App) hasBlockingModal(active *SessionTab) bool {
	return a.terminalFind != nil || a.hasOtherBlockingModal(active)
}

func (a *App) hasOtherBlockingModal(active *SessionTab) bool {
	if a.hostOpen || a.quickJump.open || a.splitPicker.open || a.commandPalette != nil || a.routeDiag != nil || a.deleteAsk || a.closeAllAsk || a.tofuOpen || a.auditOpen || a.recordingsOpen || a.replayOpen || a.aboutOpen {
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
	if active != nil && active.remoteFiles != nil && active.remoteFiles.editor != nil {
		return true
	}
	return false
}

func (a *App) terminalShouldAutoFocus(active *SessionTab) bool {
	if a.hasBlockingModal(active) {
		return false
	}
	if active != nil && active.remoteFiles != nil && active.remoteFiles.hasActiveInput() {
		return false
	}
	return true
}

func (a *App) renderEmptyWorkspaceHero(c *ui.Context) {
	// Atmospheric radial blue spotlight over deep obsidian canvas.
	ui.Column(c).Grow(1).FillWidth().Center().Padding(32).
		RadialGradient(ui.RadialGradient{
			Center: ui.Point{X: 0.5, Y: 0.43},
			Radius: 430,
			Oklab:  true,
			Stops: []ui.GradientStop{
				{Color: ui.RGBA(28, 78, 178, 0.34), At: 0},
				{Color: ui.RGBA(18, 48, 114, 0.19), At: 0.36},
				{Color: ui.RGBA(10, 24, 56, 0.08), At: 0.70},
				{Color: colCanvasBg, At: 1},
			},
		}).Children(func() {
		ui.Column(c).AlignItems(ui.Center).Gap(14).MaxWidth(520).Children(func() {
			// Frosted glass 3D terminal emblem tile
			ui.Box(c).Size(108, 108).Radius(24).Center().Margin(0, 0, 10, 0).
				LinearGradient(ui.LinearGradient{
					Angle: 145,
					Stops: []ui.GradientStop{
						{Color: ui.RGBA(120, 140, 174, 0.50), At: 0},
						{Color: ui.RGBA(46, 76, 132, 0.55), At: 0.46},
						{Color: ui.RGBA(24, 62, 134, 0.68), At: 1},
					},
				}).
				Border(1.5, ui.RGBA(147, 197, 253, 0.30)).
				BorderLinearGradient(ui.LinearGradient{
					Angle: 145,
					Stops: []ui.GradientStop{
						{Color: ui.RGBA(255, 255, 255, 0.46), At: 0},
						{Color: ui.RGBA(147, 197, 253, 0.22), At: 0.5},
						{Color: ui.RGBA(59, 130, 246, 0.42), At: 1},
					},
				}).
				InsetShadow(0, 1, 2, 0, ui.RGBA(255, 255, 255, 0.28)).
				Shadow(0, 14, 38, 2, ui.RGBA(30, 86, 212, 0.38)).
				Children(func() {
					ui.Image(c, iconHeroPromptSVG).Size(68, 68)
				})

			// Headline
			ui.Text(c, a.tr("选择主机或打开本地终端", "Select a host or open a local terminal")).
				FontSize(20).Bold().LetterSpacing(0.2).
				TextColor(colTextPrimary).TextAlign(ui.Center)

			// Glowing primary CTA button
			ui.Box(c).Margin(14, 0, 0, 0).Children(func() {
				cta := ui.ButtonBase(c).Padding(10, 24).Radius(10).Cursor(ui.CursorPointer)
				from, to := ui.Hex("#5093fb"), ui.Hex("#2664e6")
				border := ui.RGBA(191, 219, 254, 0.50)
				glow := ui.RGBA(37, 99, 235, 0.58)
				if cta.Pressed() {
					from, to = ui.Hex("#2f73f5"), ui.Hex("#1d4ed8")
					glow = ui.RGBA(37, 99, 235, 0.34)
				} else if cta.Hovered() {
					from, to = ui.Hex("#64a2fc"), ui.Hex("#2f6ff2")
					border = ui.RGBA(219, 234, 254, 0.68)
					glow = ui.RGBA(59, 130, 246, 0.72)
				}
				cta.LinearGradient(ui.LinearGradient{From: from, To: to, Angle: 180}).
					Border(1, border).
					InsetShadow(0, 1, 0, 0, ui.RGBA(255, 255, 255, 0.30)).
					Shadow(0, 6, 26, 0, glow).
					Children(func() {
						ui.Text(c, a.tr(">_ 打开本地终端", ">_ Open Local Terminal")).FontSize(14).FontWeight(600).TextColor(ui.Hex("#ffffff")).SingleLine()
					})
				if cta.Clicked() {
					a.openLocalTerminal()
				}
			})
		})
	})
}
