package desktopui

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
)

const maxWorkspacePanes = 4

type splitPickerState struct {
	open     bool
	vertical bool
	query    string
}

func (a *App) canSplitActiveSSH() bool {
	active := a.activeSessionTab()
	return active != nil && active.kind == tabKindSSH && active.workspace != nil && active.workspace.root.count() < maxWorkspacePanes
}

func (a *App) openSplitPicker(vertical bool) {
	if !a.canSplitActiveSSH() {
		return
	}
	a.touchActivity()
	a.closeSiblingModals()
	a.splitPicker = splitPickerState{
		open:     true,
		vertical: vertical,
	}
}

func (a *App) cycleWorkspacePane(delta int) {
	active := a.activeSessionTab()
	if active == nil || active.workspace == nil {
		return
	}
	var panes []*SessionTab
	for _, t := range a.tabs {
		if t.workspace == active.workspace {
			panes = append(panes, t)
		}
	}
	if len(panes) < 2 {
		return
	}
	idx := slices.Index(panes, active)
	if idx < 0 {
		return
	}
	next := (idx + delta) % len(panes)
	if next < 0 {
		next += len(panes)
	}
	a.focusTerminalPane(panes[next])
	a.touchActivity()
}

func (pane *SessionTab) promptTarget(name string) string {
	if pane == nil || pane.workspace == nil || pane.workspace.root.count() < 2 {
		return name
	}
	return fmt.Sprintf("窗格 %d · %s", pane.id, name)
}

type terminalWorkspaceTab struct {
	id        int
	root      *terminalPaneLayout
	active    *SessionTab
	zoomed    *SessionTab
	syncInput atomic.Bool
	syncMu    sync.RWMutex
	syncPanes []*SessionTab
}

func (ws *terminalWorkspaceTab) refreshSyncPanes(tabs []*SessionTab) {
	if ws == nil {
		return
	}
	var panes []*SessionTab
	for _, t := range tabs {
		if t != nil && !t.closing && t.workspace == ws {
			panes = append(panes, t)
		}
	}
	ws.syncMu.Lock()
	ws.syncPanes = panes
	ws.syncMu.Unlock()
	if len(panes) < 2 {
		ws.syncInput.Store(false)
	}
}

func (ws *terminalWorkspaceTab) snapshotSyncPanes() []*SessionTab {
	if ws == nil {
		return nil
	}
	ws.syncMu.RLock()
	defer ws.syncMu.RUnlock()
	if len(ws.syncPanes) == 0 {
		return nil
	}
	out := make([]*SessionTab, len(ws.syncPanes))
	copy(out, ws.syncPanes)
	return out
}

func (a *App) canToggleSyncInput() bool {
	active := a.activeSessionTab()
	return active != nil && active.workspace != nil && active.workspace.root.count() >= 2
}

func (a *App) isSyncInputActive() bool {
	active := a.activeSessionTab()
	return a.canToggleSyncInput() && active.workspace.syncInput.Load()
}

func (a *App) syncInputPaneCount() int {
	active := a.activeSessionTab()
	if active == nil || active.workspace == nil {
		return 0
	}
	return active.workspace.root.count()
}

func (a *App) toggleWorkspaceSyncInput() {
	active := a.activeSessionTab()
	if !a.unlocked || !a.canToggleSyncInput() || a.hasOtherBlockingModal(active) {
		return
	}
	a.touchActivity()
	active.workspace.refreshSyncPanes(a.tabs)
	next := !active.workspace.syncInput.Load()
	active.workspace.syncInput.Store(next)
	if active.term != nil {
		a.terminalFocus = active.term
	}
}

func (a *App) canZoomActivePane() bool {
	active := a.activeSessionTab()
	return active != nil && active.workspace != nil && active.workspace.root.count() >= 2
}

func (a *App) isActivePaneZoomed() bool {
	active := a.activeSessionTab()
	return active != nil && active.workspace != nil && active.workspace.zoomed != nil && active.workspace.root.count() >= 2
}

func (a *App) toggleWorkspacePaneZoom() {
	active := a.activeSessionTab()
	if !a.unlocked || active == nil || active.workspace == nil || a.hasOtherBlockingModal(active) {
		return
	}
	if active.workspace.root.count() < 2 {
		active.workspace.zoomed = nil
		return
	}
	a.touchActivity()
	if active.workspace.zoomed == active {
		active.workspace.zoomed = nil
	} else {
		active.workspace.zoomed = active
	}
	if active.term != nil {
		a.terminalFocus = active.term
	}
}

type envSeverity uint8

const (
	envNone envSeverity = iota
	envStaging
	envProd
)

func classifyEnvTag(name string) envSeverity {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return envNone
	}
	if lower == "prod" || lower == "production" ||
		strings.HasPrefix(lower, "prod-") || strings.HasPrefix(lower, "prod_") ||
		strings.HasSuffix(lower, "-prod") || strings.HasSuffix(lower, "_prod") {
		return envProd
	}
	if lower == "staging" || lower == "stage" || lower == "pre" || lower == "preprod" || lower == "uat" ||
		strings.HasPrefix(lower, "staging-") || strings.HasPrefix(lower, "staging_") ||
		strings.HasPrefix(lower, "stage-") || strings.HasPrefix(lower, "stage_") ||
		strings.HasSuffix(lower, "-staging") || strings.HasSuffix(lower, "_staging") {
		return envStaging
	}
	return envNone
}

func (a *App) hostEnvSeverity(tab *SessionTab) envSeverity {
	if tab == nil || tab.kind != tabKindSSH || len(tab.host.TagIDs) == 0 {
		return envNone
	}
	best := envNone
	for _, tid := range tab.host.TagIDs {
		for _, tag := range a.hostTags {
			if tag.ID == tid {
				if sev := classifyEnvTag(tag.Name); sev > best {
					best = sev
				}
				break
			}
		}
		if best == envProd {
			return envProd
		}
	}
	return best
}

func envAccentColor(sev envSeverity) ui.Color {
	switch sev {
	case envProd:
		return colDangerDot
	case envStaging:
		return colWarn
	default:
		return colDivider
	}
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
	group.refreshSyncPanes(a.tabs)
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

func (a *App) workspaceTabs() []*SessionTab {
	var out []*SessionTab
	for _, tab := range a.tabs {
		if group := tab.workspace; group != nil {
			if tab != group.root.firstPane() {
				continue
			}
			if group.active != nil {
				out = append(out, group.active)
			} else {
				out = append(out, tab)
			}
			continue
		}
		out = append(out, tab)
	}
	return out
}

func (a *App) switchWorkspaceTabByIndex(index int) {
	tabs := a.workspaceTabs()
	if index < 0 || index >= len(tabs) {
		return
	}
	a.touchActivity()
	a.focusTerminalPane(tabs[index])
}

func (a *App) cycleWorkspaceTab(delta int) {
	tabs := a.workspaceTabs()
	if len(tabs) < 2 {
		return
	}
	active := a.activeSessionTab()
	cur := -1
	for i, t := range tabs {
		if t == active || (active != nil && t.workspace != nil && t.workspace == active.workspace) {
			cur = i
			break
		}
	}
	if cur < 0 {
		cur = 0
	}
	next := (cur + delta) % len(tabs)
	if next < 0 {
		next += len(tabs)
	}
	a.touchActivity()
	a.focusTerminalPane(tabs[next])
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
	atLimit := pane.workspace.root.count() >= maxWorkspacePanes
	rightTip := a.tr("左右分屏 (⌘D)", "Split Right (⌘D)")
	downTip := a.tr("上下分屏 (⌘⇧D)", "Split Down (⌘⇧D)")
	pickTip := a.tr("选择主机分屏", "Split with Host")
	if !a.isDarwin() {
		rightTip = a.tr("左右分屏 (Ctrl+Shift+D)", "Split Right (Ctrl+Shift+D)")
		downTip = a.tr("上下分屏 (Ctrl+Alt+D)", "Split Down (Ctrl+Alt+D)")
	}
	if atLimit {
		limitMsg := a.tr("已达 4 窗格上限", "4-pane limit reached")
		rightTip, downTip, pickTip = limitMsg, limitMsg, limitMsg
	}

	ui.Row(c.Key("terminal-split-group")).Height(28).Radius(7).AlignItems(ui.Center).
		Background(colSurfaceBtn).Border(1, colBorder).Children(func() {
		segBtn := func(key, label, tip string, w float32, icon *ui.SVG, iconSize float32) bool {
			btn := ui.ButtonBase(c.Key(key)).Label(label).Tooltip(tip).
				Size(w, 26).Center().Radius(5).Cursor(ui.CursorPointer)
			if atLimit {
				applyDisabledButton(btn, true)
			} else if btn.Hovered() {
				btn.Background(colSurfaceBtnHover)
			}
			btn.Children(func() {
				col := colTextSecondary
				if btn.Hovered() && !atLimit {
					col = colTextPrimary
				}
				ui.Icon(c, icon).Size(iconSize, iconSize).TextColor(col)
			})
			return btn.Clicked() && !atLimit
		}

		if segBtn("split-right", a.tr("左右分屏", "Split Right"), rightTip, 28, iconSplitRightSVG, 14) {
			a.splitTerminalPane(pane, pane.host.ID, false)
		}
		ui.Box(c).Size(1, 14).Background(colDivider)
		if segBtn("split-down", a.tr("上下分屏", "Split Down"), downTip, 28, iconSplitDownSVG, 14) {
			a.splitTerminalPane(pane, pane.host.ID, true)
		}
		ui.Box(c).Size(1, 14).Background(colDivider)
		if segBtn("split-picker", a.tr("选择主机分屏", "Split with Host"), pickTip, 22, iconChevronDownSVG, 12) {
			a.openSplitPicker(false)
		}
	})
}

func (a *App) renderSplitPickerModal(c *ui.Context) {
	if !a.splitPicker.open {
		return
	}
	active := a.activeSessionTab()
	if !a.canSplitActiveSSH() {
		a.splitPicker.open = false
		return
	}

	m := ui.DialogBase(c, &a.splitPicker.open, func(backdrop, panel ui.Element) {
		styleModalPanel(backdrop, panel, 420)

		// Header: Title + Direction segmented toggle
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Text(c, a.tr("分屏连接", "Split Pane")).FontSize(15).Bold().TextColor(colTextPrimary)
			ui.Row(c).Padding(2).Gap(2).Radius(7).Background(colInputBg).Border(1, colBorder).Children(func() {
				dirBtn := func(key, label string, vertical bool, icon *ui.SVG) {
					selected := a.splitPicker.vertical == vertical
					btn := ui.ButtonBase(c.Key(key)).Padding(4, 9).Radius(5).Cursor(ui.CursorPointer)
					if selected {
						btn.Background(colAccent)
					} else if btn.Hovered() {
						btn.Background(colSurfaceBtnHover)
					}
					btn.Children(func() {
						ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
							col := colTextSecondary
							if selected {
								col = ui.Hex("#ffffff")
							}
							ui.Icon(c, icon).Size(12, 12).TextColor(col)
							ui.Text(c, label).FontSize(11).TextColor(col).SingleLine()
						})
					})
					if btn.Clicked() {
						a.splitPicker.vertical = vertical
					}
				}
				dirBtn("split-dir-right", a.tr("左右分屏", "Split Right"), false, iconSplitRightSVG)
				dirBtn("split-dir-down", a.tr("上下分屏", "Split Down"), true, iconSplitDownSVG)
			})
		})

		// Search input
		ui.SearchField(c.Key("split-picker-search"), &a.splitPicker.query).
			Placeholder(a.tr("搜索主机名称 / IP / 用户名", "Search name, IP, or user")).
			Background(colInputBg).Border(1, colBorder).Radius(7)

		q := strings.ToLower(strings.TrimSpace(a.splitPicker.query))
		matchHost := func(name, addr, user string) bool {
			if q == "" {
				return true
			}
			return strings.Contains(strings.ToLower(name), q) ||
				strings.Contains(strings.ToLower(addr), q) ||
				strings.Contains(strings.ToLower(user), q)
		}

		// Host list
		ui.Scroll(c.Key("split-picker-list")).MaxHeight(280).Children(func() {
			ui.Column(c).Gap(4).FillWidth().Children(func() {
				renderRow := func(key, title, subtitle, badge string, onPick func()) {
					btn := ui.ButtonBase(c.Key(key)).Label(title).FillWidth().Padding(8, 10).Radius(7).Cursor(ui.CursorPointer)
					if btn.Hovered() {
						btn.Background(colCardBgHover).Border(1, colBorderStrong)
					} else {
						btn.Background(colCardBg).Border(1, colBorder)
					}
					btn.Children(func() {
						ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
							ui.Column(c).Gap(2).Shrink(1).Children(func() {
								ui.Text(c, title).FontSize(12).Bold().TextColor(colTextPrimary).SingleLine()
								if subtitle != "" {
									ui.Text(c, subtitle).FontSize(11).TextColor(colTextMuted).SingleLine()
								}
							})
							if badge != "" {
								ui.Box(c).Padding(2, 6).Radius(4).Background(ui.RGBA(59, 130, 246, 0.14)).Children(func() {
									ui.Text(c, badge).FontSize(10).TextColor(colAccentText).SingleLine()
								})
							}
						})
					})
					if btn.Clicked() {
						a.splitPicker.open = false
						onPick()
					}
				}

				shown := 0
				if matchHost(active.host.Name, active.host.Address, active.host.Username) || strings.Contains("当前主机", q) || strings.Contains("current", q) {
					shown++
					renderRow("split-current-host", a.tr("连接当前主机", "Duplicate Current Host"), formatHostEndpoint(active.host), a.tr("当前", "Current"), func() {
						a.splitTerminalPane(active, active.host.ID, a.splitPicker.vertical)
					})
				}
				for _, h := range a.hosts {
					if h.ID == active.host.ID {
						continue
					}
					if !matchHost(h.Name, h.Address, h.Username) {
						continue
					}
					shown++
					host := h
					renderRow(fmt.Sprintf("split-host-%d", host.ID), host.Name, formatHostEndpoint(host), "", func() {
						a.splitTerminalPane(active, host.ID, a.splitPicker.vertical)
					})
				}
				if shown == 0 {
					ui.Box(c).Padding(20, 0).Center().Children(func() {
						ui.Text(c, a.tr("未找到匹配的主机", "No matching hosts")).FontSize(12).TextColor(colTextDim)
					})
				}
			})
		})
	})

	if m.Dismissed() {
		a.splitPicker.open = false
	}
}

func (a *App) renderTerminalLayout(c *ui.Context, active *SessionTab) {
	if active.workspace == nil || active.workspace.root.pane != nil {
		a.renderTerminalPaneWithSafeguard(c, active)
		return
	}
	if active.workspace.zoomed != nil {
		if active.workspace.root.count() < 2 || active.workspace.root.forPane(active.workspace.zoomed) == nil {
			active.workspace.zoomed = nil
		} else {
			a.renderTerminalPaneWithSafeguard(c, active.workspace.zoomed)
			return
		}
	}
	a.renderTerminalSplit(c, active.workspace.root)
}

func (a *App) renderTerminalPaneWithSafeguard(c *ui.Context, pane *SessionTab) {
	sev := a.hostEnvSeverity(pane)
	if sev == envNone {
		a.renderTerminalPane(c, pane)
		return
	}
	ui.Column(c).Grow(1).Fill().Children(func() {
		ui.Box(c).FillWidth().Height(2).Background(envAccentColor(sev))
		a.renderTerminalPane(c, pane)
	})
}

func (a *App) renderTerminalSplit(c *ui.Context, node *terminalPaneLayout) {
	if pane := node.pane; pane != nil {
		isFocused := pane == a.activeSessionTab()
		atLimit := pane.workspace != nil && pane.workspace.root.count() >= maxWorkspacePanes
		ui.Column(c.Key(pane.id)).Fill().Children(func() {
			// 2px top focus / environment safeguard indicator bar
			focusBarCol := colDivider
			if sev := a.hostEnvSeverity(pane); sev != envNone {
				focusBarCol = envAccentColor(sev)
			} else if isFocused {
				focusBarCol = colAccent
			}
			ui.Box(c).FillWidth().Height(2).Background(focusBarCol)

			headerBg := colSidebarBg
			if isFocused {
				headerBg = colTabStripBg
			}
			header := ui.Row(c.Key("pane-title")).Height(28).Padding(0, 8).Gap(6).
				AlignItems(ui.Center).Justify(ui.SpaceBetween).Background(headerBg).
				BorderWidth(0, 0, 1, 0).BorderColor(colDivider)
			showActions := header.Hovered() || isFocused
			header.Children(func() {
				label := pane.displayName()
				if pane.authPrompt != nil {
					label += a.tr(" · 待认证", " · Auth")
				}
				if pane.guardPrompt != nil {
					label += a.tr(" · 待确认", " · Confirm")
				}
				titleBtn := ui.ButtonBase(c.Key("activate-pane")).
					Label(a.trf("切换窗格 %d %s", "Focus pane %d %s", pane.id, pane.displayName())).
					Padding(2, 4).Radius(5).Cursor(ui.CursorPointer)
				if titleBtn.Hovered() {
					titleBtn.Background(colSurfaceBtnHover)
				}
				titleBtn.Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Size(6, 6).Radius(999).Background(statusDotColor(pane.status))
						textCol := colTextMuted
						if isFocused {
							textCol = colTextPrimary
						}
						ui.Text(c, label).FontSize(11).TextColor(textCol).SingleLine()
					})
				})
				if titleBtn.Clicked() {
					a.focusTerminalPane(pane)
					a.touchActivity()
				}

				ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
					if showActions && !atLimit && pane.kind == tabKindSSH {
						miniSplit := func(key, tip string, icon *ui.SVG, vertical bool) {
							btn := ui.ButtonBase(c.Key(key)).Label(tip).Tooltip(tip).
								Size(20, 20).Center().Radius(4).Cursor(ui.CursorPointer)
							if btn.Hovered() {
								btn.Background(colSurfaceBtnHover)
							}
							btn.Children(func() {
								ui.Icon(c, icon).Size(12, 12).TextColor(colTextSecondary)
							})
							if btn.Clicked() {
								a.focusTerminalPane(pane)
								a.splitTerminalPane(pane, pane.host.ID, vertical)
							}
						}
						miniSplit("pane-split-right", a.tr("向右分屏", "Split Right"), iconSplitRightSVG, false)
						miniSplit("pane-split-down", a.tr("向下分屏", "Split Down"), iconSplitDownSVG, true)
					}
					closeBtn := ui.ButtonBase(c.Key("close-pane")).
						Label(a.trf("关闭窗格 %d", "Close pane %d", pane.id)).Tooltip(a.tr("关闭窗格", "Close Pane")).
						Size(20, 20).Center().Radius(4).Cursor(ui.CursorPointer)
					if closeBtn.Hovered() {
						closeBtn.Background(colSurfaceBtnHover)
					}
					closeBtn.Children(func() {
						ui.Text(c, "×").FontSize(13).TextColor(colTextMuted).SingleLine()
					})
					if closeBtn.Clicked() {
						a.closeTabByID(pane.id)
					}
				})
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
	ws := &terminalWorkspaceTab{
		id: pane.id, root: &terminalPaneLayout{pane: pane}, active: pane,
	}
	pane.workspace = ws
	a.tabs = append(a.tabs, pane)
	ws.refreshSyncPanes(a.tabs)
	a.selectSessionTab(len(a.tabs) - 1)
}

func (a *App) activatePane(pane *SessionTab) {
	if a.pastePreview != nil && (pane == nil || a.pastePreview.tabID != pane.id) {
		a.clearPastePreview()
	}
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
