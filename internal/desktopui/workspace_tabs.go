package desktopui

import (
	"fmt"
	"slices"
	"strings"
	"sync/atomic"

	"ssh-guard/internal/sshproxy"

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
	var storage [maxWorkspacePanes]*SessionTab
	panes := active.workspace.root.orderedPanes(storage[:0])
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
	collapsed bool
	root      *terminalPaneLayout
	active    *SessionTab
	zoomed    *SessionTab
	syncInput atomic.Bool
}

func (ws *terminalWorkspaceTab) refreshSyncPanes(tabs []*SessionTab) {
	// Publish a fresh immutable slice to each input queue. The workspace
	// and its pane list are only accessed from the UI thread.
	var conns []*TabConn
	for _, t := range tabs {
		if t != nil && !t.closing && t.workspace == ws && t.conn != nil {
			conns = append(conns, t.conn)
		}
	}
	if ws.root.count() < 2 {
		ws.syncInput.Store(false)
	}
	var targets []*TabConn
	if ws.syncInput.Load() {
		targets = conns
	}
	for _, conn := range conns {
		conn.mu.Lock()
		conn.syncTargets = targets
		conn.mu.Unlock()
	}
}

func (a *App) canToggleSyncInput() bool {
	active := a.activeSessionTab()
	return active != nil && active.workspace != nil && active.workspace.root.count() >= 2
}

func (a *App) isSyncInputActive() bool {
	active := a.activeSessionTab()
	return a.canToggleSyncInput() && active.workspace.syncInput.Load()
}

type syncRecipient struct {
	pane    *SessionTab
	live    *sshproxy.LiveSession
	attempt uint64
}

// Use the same live connections as TabConn.Write, including zoomed-out panes.
func (a *App) syncRecipients(source *SessionTab) []syncRecipient {
	if source == nil || source.workspace == nil || !source.workspace.syncInput.Load() {
		return nil
	}
	var recipients []syncRecipient
	for _, pane := range a.tabs {
		if pane.workspace != source.workspace || pane.closing || pane.conn == nil {
			continue
		}
		if live := pane.conn.liveSession(); live != nil {
			recipients = append(recipients, syncRecipient{pane, live, pane.dialAttempt})
		}
	}
	return recipients
}

func (a *App) toggleWorkspaceSyncInput() {
	active := a.activeSessionTab()
	if !a.unlocked || !a.canToggleSyncInput() || a.hasOtherBlockingModal(active) {
		return
	}
	a.touchActivity()
	next := !active.workspace.syncInput.Load()
	if next {
		for _, pane := range a.tabs {
			if pane.workspace == active.workspace && pane.snippet != nil && pane.snippet.ai {
				a.cancelPaneSnippet(pane)
			}
		}
	}
	active.workspace.syncInput.Store(next)
	active.workspace.refreshSyncPanes(a.tabs)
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

func envAccentColor(c *ui.Context, sev envSeverity) ui.Color {
	palette := colors(c)
	switch sev {
	case envProd:
		return palette.DangerDot
	case envStaging:
		return palette.Warn
	default:
		return palette.Divider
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
			a.pushToast(a.tr("无法分屏", "Could not split pane"), a.tr("读取主机配置失败: ", "Could not load host: ")+err.Error(), "error")
			return
		}
	}
	pane, err := a.newSSHPane(*host)
	if err != nil {
		a.pushToast(a.tr("无法分屏", "Could not split pane"), err.Error(), "error")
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
	pane.sequence = a.nextSessionSequence(pane)
	*leaf = terminalPaneLayout{
		first: &terminalPaneLayout{pane: source}, second: &terminalPaneLayout{pane: pane},
		vertical: vertical, percent: 50,
	}
	after := a.activeTab + 1
	for after < len(a.tabs) && a.tabs[after].workspace == group {
		after++
	}
	a.tabs = slices.Insert(a.tabs, after, pane)
	group.zoomed = nil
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
	if pane != nil && a.activeSessionTab() == pane {
		a.releaseHostSearchFocus()
		if pane.remoteFiles != nil {
			pane.remoteFiles.releaseKeyboardFocus()
		}
		a.revealActiveSession()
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
	limit := pane.workspace.root.count() >= maxWorkspacePanes
	button := func(key string, icon *ui.SVG, label, tip string) ui.Element {
		if limit {
			tip = a.tr("已达 4 窗格上限", "4-pane limit reached")
		}
		return iconToolButtonWithTip(c.Key(key), icon, label, tip, false, limit)
	}
	right := a.tr("左右分屏", "Split Right")
	down := a.tr("上下分屏", "Split Down")
	picker := a.tr("选择主机分屏", "Split with Host")
	button("split-right", iconSplitRightSVG, right, right+" ("+a.paletteShortcut("⌘D", "Ctrl+Shift+D")+")").
		OnClick(func() { a.splitTerminalPane(pane, pane.host.ID, false) })
	button("split-down", iconSplitDownSVG, down, down+" ("+a.paletteShortcut("⌘⇧D", "Ctrl+Alt+D")+")").
		OnClick(func() { a.splitTerminalPane(pane, pane.host.ID, true) })
	button("split-picker", iconChevronDownSVG, picker, picker).Size(18, 26).OnClick(func() { a.openSplitPicker(false) })
}

func (a *App) renderSplitPickerModal(c *ui.Context) {
	palette := colors(c)
	if !a.splitPicker.open {
		return
	}
	active := a.activeSessionTab()
	if !a.canSplitActiveSSH() {
		a.splitPicker.open = false
		return
	}

	m := ui.DialogBase(c, &a.splitPicker.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 420)

		// Header: Title + Direction segmented toggle
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Text(c, a.tr("分屏连接", "Split Pane")).FontSize(15).Bold().TextColor(palette.TextPrimary)
			ui.Row(c).Padding(2).Gap(2).Radius(7).Background(palette.InputBg).Border(1, palette.Border).Children(func() {
				dirBtn := func(key, label string, vertical bool, icon *ui.SVG) {
					selected := a.splitPicker.vertical == vertical
					btn := ui.ButtonBase(c.Key(key)).Padding(4, 9).Radius(5).Cursor(ui.CursorPointer)
					if selected {
						btn.Background(palette.Accent)
					} else if btn.Hovered() {
						btn.Background(palette.SurfaceBtnHover)
					}
					btn.Children(func() {
						ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
							col := palette.TextSecondary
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
			Background(palette.InputBg).Border(1, palette.Border).Radius(7)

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
						btn.Background(palette.CardBgHover).Border(1, palette.BorderStrong)
					} else {
						btn.Background(palette.CardBg).Border(1, palette.Border)
					}
					btn.Children(func() {
						ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
							ui.Column(c).Gap(2).Shrink(1).Children(func() {
								ui.Text(c, title).FontSize(12).Bold().TextColor(palette.TextPrimary).SingleLine()
								if subtitle != "" {
									ui.Text(c, subtitle).FontSize(11).TextColor(palette.TextMuted).SingleLine()
								}
							})
							if badge != "" {
								ui.Box(c).Padding(2, 6).Radius(4).Background(ui.RGBA(59, 130, 246, 0.14)).Children(func() {
									ui.Text(c, badge).FontSize(10).TextColor(palette.AccentText).SingleLine()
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
				labels := a.inventoryLabels()
				for _, h := range a.hosts {
					if h.ID == active.host.ID || !canConnectHost(&h) {
						continue
					}
					if !matchHost(h.Name, h.Address, h.Username) {
						continue
					}
					shown++
					detail := formatHostEndpoint(h)
					if labels[h.ID] != h.Name {
						detail = ""
					}
					renderRow(fmt.Sprintf("split-host-%d", h.ID), labels[h.ID], detail, "", func() {
						a.splitTerminalPane(active, h.ID, a.splitPicker.vertical)
					})
				}
				if shown == 0 {
					ui.Box(c).Padding(20, 0).Center().Children(func() {
						ui.Text(c, a.tr("未找到匹配的主机", "No matching hosts")).FontSize(12).TextColor(palette.TextDim)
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
	var left float32
	if a.sidebarDocked {
		left = 5
	}
	ui.Column(c.Key("terminal-layout")).Fill().Grow(1).MinHeight(0).Padding(0, 6, 6, left).Children(func() {
		group := active.workspace
		if group == nil || group.root.count() < 2 {
			a.renderTerminalFrame(c, active, false)
			return
		}
		if group.zoomed != nil {
			if group.root.forPane(group.zoomed) != nil {
				a.renderTerminalFrame(c, group.zoomed, true)
				return
			}
			group.zoomed = nil
		}
		a.renderTerminalSplit(c, group.root)
	})
}

func (a *App) renderTerminalFrame(c *ui.Context, pane *SessionTab, split bool) {
	palette := colors(c)
	border := palette.Divider
	if split && pane == a.activeSessionTab() {
		border = palette.SuccessBorder
	}
	ui.Column(c.Key(pane.id)).Fill().Grow(1).MinHeight(0).Clip().Radius(9).Border(1, border).
		Background(palette.TopBarBg).Children(func() {
		if sev := a.hostEnvSeverity(pane); sev != envNone {
			ui.Box(c).FillWidth().Height(2).Background(envAccentColor(c, sev))
		}
		if split {
			a.renderPaneHeader(c, pane)
		}
		a.renderTerminalPane(c, pane)
	})
}

func (a *App) renderPaneHeader(c *ui.Context, pane *SessionTab) {
	palette := colors(c)
	active := a.activeSessionTab()
	blocked := a.hasOtherBlockingModal(active)
	caption := a.panePosition(pane.workspace.root, pane)
	if !sameSessionTarget(pane, active) {
		caption = a.sessionName(pane)
	}
	var directory string
	if pane.conn != nil {
		if live := pane.conn.liveSession(); live != nil {
			directory = live.WorkingDirectory().Path
		}
	}
	zoom, zoomIcon := a.tr("放大窗格", "Zoom Pane"), iconExpandPaneSVG
	if pane.workspace.zoomed != nil {
		zoom, zoomIcon = a.tr("还原分屏", "Restore Panes"), iconRestorePaneSVG
	}
	toggleZoom := func() {
		if !pane.closing && !a.hasOtherBlockingModal(a.activeSessionTab()) {
			a.focusTerminalPane(pane)
			a.toggleWorkspacePaneZoom()
		}
	}
	ui.Row(c.Key("pane-header")).Height(33).FillWidth().AlignItems(ui.Center).Padding(0, 5, 0, 11).Gap(3).
		BorderWidth(0, 0, 1, 0).BorderColor(palette.Divider).Children(func() {
		label := a.trf("切换窗格 %d %s", "Focus pane %d %s", pane.id, pane.displayName())
		title := ui.ButtonBase(c.Key("focus")).Label(label).Tooltip(a.paneLabel(pane)).AccessSelected(pane == active).
			Height(32).Grow(1).Basis(0).MinWidth(0).Cursor(ui.CursorPointer).Disabled(blocked)
		title.Children(func() {
			ui.Row(c).AlignItems(ui.Center).FillWidth().Gap(8).Children(func() {
				tint := palette.TextMuted
				if pane == active {
					tint = palette.Success
				}
				if pane.status != "connected" {
					tint = statusDotColor(c, pane.status)
				}
				ui.Icon(c, iconTerminalSVG).Size(14, 14).TextColor(tint)
				ui.Text(c, caption).SingleLine().TruncateMiddle().Shrink(1).FontSize(12).FontWeight(500).TextColor(palette.TextSecondary)
				if directory != "" {
					ui.Text(c, directory).SingleLine().TruncateMiddle().Shrink(1).FontSize(12).TextColor(palette.TextMuted)
				}
			})
		})
		if title.DoubleClicked() {
			toggleZoom()
		} else if title.Clicked() {
			a.touchActivity()
			a.focusTerminalPane(pane)
		}
		if !a.showingSessionTree() && pane.workspace.zoomed == nil {
			a.renderPaneSignals(c, []*SessionTab{pane})
		}
		iconToolButton(c.Key("zoom"), zoomIcon, zoom, false, blocked).Size(23, 23).OnClick(toggleZoom)
		closeLabel := a.trf("关闭窗格 %d", "Close pane %d", pane.id)
		iconToolButtonWithTip(c.Key("close"), iconCloseSVG, closeLabel, a.tr("关闭窗格", "Close Pane"), false, !a.canCloseSessions()).
			Size(23, 23).OnClick(func() {
			if a.canCloseSessions() && !pane.closing {
				a.closeTabByID(pane.id)
			}
		})
	})
}

func (a *App) renderTerminalSplit(c *ui.Context, node *terminalPaneLayout) {
	if pane := node.pane; pane != nil {
		ui.Box(c.Key(pane.id)).Fill().Padding(3).Children(func() {
			a.renderTerminalFrame(c, pane, true)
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
	pane.sequence = a.nextSessionSequence(pane)
	a.tabs = append(a.tabs, pane)
	ws.refreshSyncPanes(a.tabs)
	a.selectSessionTab(len(a.tabs) - 1)
	a.releaseHostSearchFocus()
	a.revealActiveSession()
	a.terminalFocus = pane.term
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
