package desktopui

import (
	"fmt"
	"slices"
	"strings"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func (a *App) filteredHosts() []store.Host {
	q := strings.ToLower(strings.TrimSpace(a.hostQuery))
	if q == "" && a.groupFilter == 0 && a.tagFilter == 0 && a.bastionFilter == 0 {
		return a.hosts
	}
	wantGroup := a.groupFilter
	if wantGroup == ungroupedHostFilter {
		wantGroup = 0
	}
	var out []store.Host
	for _, h := range a.hosts {
		if a.groupFilter != 0 && h.GroupID != wantGroup {
			continue
		}
		if a.tagFilter != 0 && !slices.Contains(h.TagIDs, a.tagFilter) {
			continue
		}
		if a.bastionFilter != 0 && !slices.Contains(h.JumpIDs, a.bastionFilter) {
			continue
		}
		if q == "" || strings.Contains(strings.ToLower(h.Name), q) ||
			strings.Contains(strings.ToLower(h.Address), q) ||
			strings.Contains(strings.ToLower(h.Username), q) ||
			strings.Contains(strings.ToLower(h.Notes), q) {
			out = append(out, h)
		}
	}
	return out
}

func (a *App) openTabCountForHost(hostID int64) int {
	n := 0
	for _, t := range a.tabs {
		if t.kind == tabKindSSH && t.host.ID == hostID {
			n++
		}
	}
	return n
}

func (a *App) openLocalTabCount() int {
	n := 0
	for _, t := range a.tabs {
		if t.kind == tabKindLocal {
			n++
		}
	}
	return n
}

func formatHostEndpoint(h store.Host) string {
	if h.Port == 0 || h.Port == 22 {
		return fmt.Sprintf("%s@%s", h.Username, h.Address)
	}
	return fmt.Sprintf("%s@%s:%d", h.Username, h.Address, h.Port)
}

type hostGroupSection struct {
	id    int64
	name  string
	hosts []store.Host
}

func (a *App) groupHostsForSidebar(hosts []store.Host) []hostGroupSection {
	if len(a.hostGroups) == 0 {
		return []hostGroupSection{{id: 0, hosts: hosts}}
	}
	byGroup := make(map[int64][]store.Host, len(a.hostGroups)+1)
	for _, h := range hosts {
		byGroup[h.GroupID] = append(byGroup[h.GroupID], h)
	}
	var sections []hostGroupSection
	seen := make(map[int64]bool, len(a.hostGroups))
	for _, g := range a.hostGroups {
		seen[g.ID] = true
		if list := byGroup[g.ID]; len(list) > 0 {
			sections = append(sections, hostGroupSection{id: g.ID, name: g.Name, hosts: list})
		}
	}
	// Ungrouped or orphaned group IDs fall into "未分组"
	var ungrouped []store.Host
	for _, h := range hosts {
		if h.GroupID == 0 || !seen[h.GroupID] {
			ungrouped = append(ungrouped, h)
		}
	}
	if len(ungrouped) > 0 {
		sections = append(sections, hostGroupSection{id: 0, name: "未分组", hosts: ungrouped})
	}
	return sections
}

func hostAuthSummary(h store.Host) (label string, color ui.Color, icon *ui.SVG) {
	switch {
	case h.AuthType == store.AuthPending:
		return "待配置凭据", colWarn, iconKeySVG
	case h.SSHKeyID != 0:
		return "共享密钥", colAccentText, iconKeySVG
	case h.AuthType == store.AuthPrivateKey:
		return "公私钥", colAccentText, iconKeySVG
	case h.AuthType == store.AuthAgent:
		return "SSH Agent", colAccentText, iconKeySVG
	case h.AuthType == store.AuthInteractive:
		return "交互认证", ui.Hex("#c084fc"), iconKeySVG
	default:
		return "密码", colTextMuted, iconLockSVG
	}
}

func hostRouteSummary(h store.Host) string {
	var parts []string
	if h.IsBastion {
		parts = append(parts, "跳板机")
	}
	if h.RouteMode == store.RoutePTYJump {
		parts = append(parts, "PTY跳板")
	} else if h.RouteMode == store.RouteProxyCommand {
		parts = append(parts, "ProxyCommand")
	}
	if len(h.JumpIDs) > 0 {
		parts = append(parts, fmt.Sprintf("跳板×%d", len(h.JumpIDs)))
	}
	if h.ForwardAgent {
		parts = append(parts, "Agent转发")
	}
	if h.ProxyKind == store.ProxyHTTP {
		parts = append(parts, "HTTP代理")
	} else if h.ProxyKind == store.ProxySOCKS5 {
		parts = append(parts, "SOCKS5代理")
	}
	return strings.Join(parts, " · ")
}

func buildHostTooltip(h store.Host, authLabel, routeSummary string, tagNames map[int64]string, openCount int) string {
	lines := []string{
		fmt.Sprintf("%s (%s)", h.Name, formatHostEndpoint(h)),
		"认证: " + authLabel,
	}
	if h.GuardEnabled {
		lines = append(lines, "命令守卫: 已开启")
	}
	if h.RecordingDisabled {
		lines = append(lines, "会话录制: 已关闭")
	}
	if h.RoutePending {
		lines = append(lines, "状态: 路由待配置")
	} else if h.KnownHostFP != "" {
		lines = append(lines, "指纹: 已绑定")
	} else {
		lines = append(lines, "指纹: 待首次验证")
	}
	if routeSummary != "" {
		lines = append(lines, "路由: "+routeSummary)
	}
	if len(h.TagIDs) > 0 {
		var tags []string
		for _, tid := range h.TagIDs {
			if name := tagNames[tid]; name != "" {
				tags = append(tags, "#"+name)
			}
		}
		if len(tags) > 0 {
			lines = append(lines, "标签: "+strings.Join(tags, " "))
		}
	}
	if openCount > 0 {
		lines = append(lines, fmt.Sprintf("活跃会话: %d 个", openCount))
	}
	lines = append(lines, "双击连接 · 右键更多操作")
	return strings.Join(lines, "\n")
}

func (a *App) renderCompactHostRow(c *ui.Context, h store.Host, active *SessionTab, tagNames map[int64]string) {
	isActive := active != nil && active.kind == tabKindSSH && active.host.ID == h.ID
	openCount := a.openTabCountForHost(h.ID)
	canConnect := !h.RoutePending && h.AuthType != store.AuthPending
	authLabel, authColor, authIcon := hostAuthSummary(h)
	routeSummary := hostRouteSummary(h)
	hasJumpBadge := h.IsBastion || len(h.JumpIDs) > 0 || h.RouteMode == store.RoutePTYJump || h.RouteMode == store.RouteProxyCommand
	menuOpen := a.hostMenuID == h.ID

	rowBg := ui.RGBA(17, 24, 36, 0.45)
	rowBorder := ui.RGBA(28, 38, 55, 0.55)
	if isActive {
		rowBg = ui.Hex("#111c28")
		rowBorder = ui.RGBA(52, 211, 153, 0.52)
	}

	row := ui.Column(c.Key(h.ID)).FillWidth().Padding(7, 9).Gap(2).Radius(8).
		Background(rowBg).Border(1, rowBorder).Cursor(ui.CursorPointer).
		Tooltip(buildHostTooltip(h, authLabel, routeSummary, tagNames, openCount))
	isHovered := row.Hovered() || menuOpen
	if !isActive && isHovered {
		row.Background(colCardBgHover).Border(1, colBorderStrong)
	}
	if row.DoubleClicked() && canConnect {
		a.touchActivity()
		a.connectHost(h.ID)
	}

	// Context menu (triggered by right-click on the row or clicking the "⋯" button)
	cm := ui.ContextMenuBase(c.Key(fmt.Sprintf("host-menu-%d", h.ID)), row, &menuOpen)
	if menuOpen && a.hostMenuID != h.ID {
		a.hostMenuID = h.ID
	} else if !menuOpen && a.hostMenuID == h.ID {
		a.hostMenuID = 0
	}
	cm.Popup(func(menuPanel ui.Element) {
		menuPanel.MinWidth(156).Padding(5).Gap(2).Radius(8).
			Background(colModalBg).Border(1, colBorderStrong).
			Shadow(0, 12, 32, 0, ui.RGBA(0, 0, 0, 0.55))

		if canConnect {
			if contextMenuItem(c, cm, "连接").Clicked() {
				a.hostMenuID = 0
				a.touchActivity()
				a.connectHost(h.ID)
			}
			if a.canSplitActiveSSH() {
				if contextMenuItem(c, cm, "在右侧分屏打开").Clicked() {
					a.hostMenuID = 0
					if cur := a.activeSessionTab(); cur != nil {
						a.splitTerminalPane(cur, h.ID, false)
					}
				}
				if contextMenuItem(c, cm, "在下方分屏打开").Clicked() {
					a.hostMenuID = 0
					if cur := a.activeSessionTab(); cur != nil {
						a.splitTerminalPane(cur, h.ID, true)
					}
				}
			}
		}
		if contextMenuItem(c, cm, "编辑").Clicked() {
			a.hostMenuID = 0
			a.touchActivity()
			a.openEditHostModal(h)
		}
		if h.IsBastion {
			ui.Divider(c).Background(colDivider)
			targetLabel := "查看下属目标"
			if a.bastionFilter == h.ID {
				targetLabel = "取消跳板筛选"
			}
			if contextMenuItem(c, cm, targetLabel).Clicked() {
				a.hostMenuID = 0
				a.touchActivity()
				if a.bastionFilter == h.ID {
					a.bastionFilter = 0
				} else {
					a.bastionFilter = h.ID
				}
			}
			if contextMenuItem(c, cm, "临时直连").Clicked() {
				a.hostMenuID = 0
				a.openQuickJumpModal(h.ID)
			}
		}
		ui.Divider(c).Background(colDivider)
		delBtn := ui.ButtonBase(c).FillWidth().Padding(6, 10).Radius(6).Cursor(ui.CursorPointer)
		if delBtn.Hovered() {
			delBtn.Background(colDangerBg)
		}
		delBtn.Children(func() {
			ui.Text(c, "删除").FontSize(12).TextColor(colDanger)
		})
		if delBtn.Clicked() {
			a.hostMenuID = 0
			a.touchActivity()
			target := h
			a.deleteTarget = &target
			a.deleteAsk = true
		}
	})

	row.Children(func() {
		// Line 1: status dot + host name + compact right badges
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Grow(1).Shrink(1).Children(func() {
				dotColor := colTextDim
				if openCount > 0 {
					dotColor = colSuccess
				} else if !canConnect {
					dotColor = colWarn
				}
				ui.Box(c).Size(6, 6).Radius(999).Background(dotColor).Shrink(0)
				ui.Text(c, h.Name).FontSize(13).Bold().TextColor(colTextPrimary).SingleLine().Shrink(1)
			})
			ui.Row(c).AlignItems(ui.Center).Gap(4).Shrink(0).Children(func() {
				if h.GuardEnabled {
					ui.Icon(c, iconShieldLockSVG).Size(12, 12).TextColor(colAccentText).Tooltip("已开启命令守卫")
				}
				ui.Icon(c, authIcon).Size(12, 12).TextColor(authColor).Tooltip("认证: " + authLabel)
				if hasJumpBadge {
					ui.Icon(c, iconJumpSVG).Size(12, 12).TextColor(colTextMuted).Tooltip(routeSummary)
				}
				if openCount > 0 {
					ui.Box(c).Padding(1, 5).Radius(999).Background(colSuccessBg).Border(1, colSuccessBorder).Children(func() {
						ui.Text(c, fmt.Sprintf("%d", openCount)).FontSize(10).Bold().TextColor(colSuccess).SingleLine()
					})
				}
			})
		})

		// Line 2: user@host[:port] + hover quick actions (or subtle status)
		ui.Row(c).FillWidth().Height(20).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, formatHostEndpoint(h)).FontSize(11).TextColor(colTextMuted).SingleLine().Shrink(1).Margin(0, 0, 0, 12)
			if isHovered {
				ui.Row(c).AlignItems(ui.Center).Gap(3).Shrink(0).Children(func() {
					playBtn := ui.ButtonBase(c.Key(fmt.Sprintf("host-connect-%d", h.ID))).
						Label("连接").Tooltip("连接").Size(20, 20).Center().Radius(5).Cursor(ui.CursorPointer)
					if !canConnect {
						playBtn.Disabled(true).Opacity(0.45).Cursor(ui.CursorDefault)
					} else if playBtn.Hovered() {
						playBtn.Background(colAccent)
					} else {
						playBtn.Background(ui.RGBA(59, 130, 246, 0.22))
					}
					playBtn.Children(func() {
						iconCol := colAccentText
						if playBtn.Hovered() && canConnect {
							iconCol = colTextPrimary
						}
						ui.Icon(c, iconPlaySVG).Size(11, 11).TextColor(iconCol)
					})
					if playBtn.Clicked() && canConnect {
						a.touchActivity()
						a.connectHost(h.ID)
					}

					moreBtn := ui.ButtonBase(c.Key(fmt.Sprintf("host-more-%d", h.ID))).
						Label("更多操作").Tooltip("更多操作").Size(20, 20).Center().Radius(5).Cursor(ui.CursorPointer)
					if moreBtn.Hovered() || menuOpen {
						moreBtn.Background(colSurfaceBtnHover)
					} else {
						moreBtn.Background(colSurfaceBtn)
					}
					moreBtn.Children(func() {
						ui.Icon(c, iconMoreSVG).Size(12, 12).TextColor(colTextSecondary)
					})
					if moreBtn.Clicked() {
						a.touchActivity()
						if a.hostMenuID == h.ID {
							a.hostMenuID = 0
						} else {
							a.hostMenuID = h.ID
						}
					}
				})
			} else {
				ui.Row(c).AlignItems(ui.Center).Gap(3).Shrink(0).Children(func() {
					switch {
					case h.RoutePending:
						ui.Icon(c, iconJumpSVG).Size(11, 11).TextColor(colWarn).Tooltip("路由待配置")
					case h.AuthType == store.AuthPending:
						ui.Icon(c, iconKeySVG).Size(11, 11).TextColor(colWarn).Tooltip("待配置凭据")
					case h.KnownHostFP == "":
						ui.Icon(c, iconFingerprintSVG).Size(11, 11).TextColor(colTextDim).Opacity(0.4).Tooltip("指纹待验证")
					default:
						ui.Icon(c, iconFingerprintSVG).Size(11, 11).TextColor(colTextDim).Tooltip("已绑定指纹")
					}
				})
			}
		})
	})
}

func (a *App) renderSidebar(c *ui.Context) {
	active := a.activeSessionTab()

	ui.Column(c).Width(288).FillHeight().Background(colSidebarBg).
		BorderWidth(0, 1, 0, 0).BorderColor(colDivider).Children(func() {
		// Sidebar header (aligned with 48px top bar)
		ui.Row(c).Height(48).Padding(0, 12).Justify(ui.SpaceBetween).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(colDivider).Children(func() {
			ui.Text(c, "SSH-Guard").FontSize(15).Bold().TextColor(colTextPrimary).SingleLine()
			if glowPrimaryButton(c, "+ 主机", 5, 10).Clicked() {
				a.touchActivity()
				a.openAddHostModal()
			}
		})

		// Host search box + group/tag settings button on one compact row
		ui.Row(c).Padding(8, 12, 4, 12).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Grow(1).Shrink(1).Children(func() {
				sf := ui.SearchField(c.Key("host-search"), &a.hostQuery).
					Placeholder("搜索主机名称 / IP / 用户名").
					Background(colInputBg).Border(1, colBorder).Radius(7)
				if sf.Changed() {
					a.touchActivity()
				}
			})
			settingsBtn := iconToolButton(c.Key("manage-labels"), iconSettingsSVG, "管理分组和标签", a.hostLabels.open).
				Size(28, 28).Border(1, colBorder)
			if !a.hostLabels.open && !settingsBtn.Hovered() && !settingsBtn.Pressed() {
				settingsBtn.Background(colSurfaceBtn)
			}
			if settingsBtn.Clicked() {
				a.touchActivity()
				a.closeSiblingModals()
				a.hostLabels = hostLabelDialog{open: true}
			}
		})

		a.renderInventoryFilters(c)
		if a.bastionFilter != 0 {
			bName := fmt.Sprintf("#%d", a.bastionFilter)
			for _, h := range a.hosts {
				if h.ID == a.bastionFilter {
					bName = h.Name
					break
				}
			}
			ui.Row(c).Padding(4, 12).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "跳板视角: "+bName).FontSize(11).TextColor(colAccentText).SingleLine().Shrink(1)
				if subtleButton(c.Key("reset-bastion-filter"), "重置", 2, 7).Clicked() {
					a.bastionFilter = 0
				}
			})
		}

		tagNames := make(map[int64]string, len(a.hostTags))
		for _, t := range a.hostTags {
			tagNames[t.ID] = t.Name
		}

		// Host list (collapsible groups + compact 2-line rows)
		hosts := a.filteredHosts()
		forceExpand := strings.TrimSpace(a.hostQuery) != "" || a.bastionFilter != 0 || a.groupFilter != 0 || a.tagFilter != 0
		ui.Scroll(c.Key("host-scroll")).Grow(1).Padding(4, 10, 10, 10).Gap(4).Children(func() {
			if len(hosts) == 0 {
				isFiltered := strings.TrimSpace(a.hostQuery) != "" || a.groupFilter != 0 || a.tagFilter != 0 || a.bastionFilter != 0
				msg := "暂无主机，点击右上角「+ 主机」添加"
				if isFiltered {
					msg = "未找到匹配的主机"
				}
				ui.Column(c).Padding(28, 12).Gap(10).Center().Children(func() {
					ui.Text(c, msg).FontSize(12).TextColor(colTextDim).TextAlign(ui.Center)
					if isFiltered {
						if subtleButton(c, "重置筛选", 5, 12).Clicked() {
							a.hostQuery = ""
							a.groupFilter = 0
							a.tagFilter = 0
							a.bastionFilter = 0
						}
					} else {
						if subtleButton(c, "导入 OpenSSH 配置", 5, 12).Clicked() {
							a.openHostImport()
						}
					}
				})
				return
			}

			sections := a.groupHostsForSidebar(hosts)
			showGroupHeaders := len(a.hostGroups) > 0
			for _, sec := range sections {
				collapsed := showGroupHeaders && !forceExpand && a.collapsedGroups[sec.id]
				if showGroupHeaders {
					hdr := ui.ButtonBase(c.Key(fmt.Sprintf("group-hdr-%d", sec.id))).
						FillWidth().Padding(4, 6).Radius(6).Cursor(ui.CursorPointer)
					if hdr.Hovered() {
						hdr.Background(ui.RGBA(148, 163, 184, 0.08))
					}
					hdr.Children(func() {
						ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(5).Shrink(1).Children(func() {
								chev := iconChevronDownSVG
								if collapsed {
									chev = iconChevronRightSVG
								}
								ui.Icon(c, chev).Size(12, 12).TextColor(colTextDim)
								ui.Text(c, sec.name).FontSize(11).FontWeight(600).TextColor(colTextMuted).SingleLine().Shrink(1)
							})
							ui.Text(c, fmt.Sprintf("%d", len(sec.hosts))).FontSize(10).TextColor(colTextDim).Shrink(0)
						})
					})
					if hdr.Clicked() {
						a.touchActivity()
						if a.collapsedGroups == nil {
							a.collapsedGroups = make(map[int64]bool)
						}
						a.collapsedGroups[sec.id] = !a.collapsedGroups[sec.id]
					}
				}
				if collapsed {
					continue
				}
				for _, host := range sec.hosts {
					a.renderCompactHostRow(c, host, active, tagNames)
				}
			}
		})

		// Sidebar footer icon bar (matches redesigned 4-item vertical icon navigation)
		ui.Row(c).Padding(6, 8).Gap(2).AlignItems(ui.Center).
			Background(colSidebarBg).
			BorderWidth(1, 0, 0, 0).BorderColor(colDivider).Children(func() {
			if sidebarFooterItem(c, iconVideoCamSVG, "录像").Clicked() {
				a.touchActivity()
				a.openRecordingsModal()
			}
			if sidebarFooterItem(c, iconAuditDocSVG, "审计").Clicked() {
				a.touchActivity()
				a.openAuditModal()
			}
			if sidebarFooterItem(c, iconDatabaseSVG, "数据目录").Clicked() {
				a.touchActivity()
				go func() {
					if err := a.openDirFn(a.dataDir); err != nil {
						a.runUI(func() {
							a.pushToast("无法打开数据目录", err.Error(), "error")
						})
					}
				}()
			}
			if sidebarFooterItem(c, iconLockSVG, "锁定").Clicked() {
				a.LockVault("")
			}
		})
	})
}
