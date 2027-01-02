package desktopui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

// A saved host can be edited while its old connection is still open. Temporary
// targets all have ID zero and may use different bastions for the same endpoint.
func sameSessionTarget(pane, other *SessionTab) bool {
	if pane.kind != other.kind || pane.ephemeral != other.ephemeral {
		return false
	}
	if pane.kind == tabKindLocal {
		return pane.displayName() == other.displayName()
	}
	h, o := &pane.host, &other.host
	if pane.ephemeral && (h.RouteMode == store.RoutePTYJump || o.RouteMode == store.RoutePTYJump) {
		// Two organizations can use the same address and the same bastion.
		return h.PTYJumpConfig == o.PTYJumpConfig && slices.Equal(h.JumpIDs, o.JumpIDs)
	}
	return sameSSHEndpoint(*h, *o)
}

func sameSSHEndpoint(h, o store.Host) bool {
	return h.ID == o.ID && h.Username == o.Username && h.Address == o.Address && h.Port == o.Port && slices.Equal(h.JumpIDs, o.JumpIDs)
}

// Reconnecting loads the latest endpoint for a saved host. Two groups that
// currently use different addresses can therefore become identical later.
func sharesSessionSequence(pane, other *SessionTab) bool {
	if pane.kind == tabKindSSH && pane.host.ID > 0 {
		return other.kind == tabKindSSH && pane.host.ID == other.host.ID
	}
	return sameSessionTarget(pane, other)
}

// Allocate once when a pane joins its group. Positions can move as panes
// close, but a surviving connection keeps its suffix.
func (a *App) nextSessionSequence(pane *SessionTab) int {
	next := 1
	for _, other := range a.tabs {
		if !sharesSessionSequence(pane, other) {
			continue
		}
		if pane.workspace != nil && pane.workspace == other.workspace {
			return other.sequence
		}
		next = max(next, other.sequence+1)
	}
	return next
}

// Pick the shortest distinguishing endpoint component that is unique among
// all candidates with this name. A full endpoint may be needed for three or
// more candidates that share some of their fields.
func (a *App) distinguishHost(host *store.Host, peers []*store.Host) string {
	if len(peers) == 0 {
		return host.Name
	}
	byAddress, byUser, byPort := true, true, true
	sameEndpoint := false
	for _, other := range peers {
		byAddress = byAddress && host.Address != other.Address
		byUser = byUser && host.Username != other.Username
		byPort = byPort && host.Port != other.Port
		if host.Address == other.Address && host.Username == other.Username && host.Port == other.Port {
			sameEndpoint = true
			if slices.Equal(host.JumpIDs, other.JumpIDs) {
				return fmt.Sprintf("%s · #%d", host.Name, host.ID)
			}
		}
	}
	switch {
	case sameEndpoint:
		label := host.Name
		if slices.ContainsFunc(peers, func(other *store.Host) bool { return slices.Equal(host.JumpIDs, other.JumpIDs) }) {
			label += " · " + formatHostEndpoint(*host)
		}
		return label + " · " + a.jumpRouteLabel(host.JumpIDs)
	case byAddress:
		return host.Name + " · " + host.Address
	case byUser:
		return host.Name + " · " + host.Username
	case byPort:
		return host.Name + " · " + strconv.Itoa(host.Port)
	default:
		return host.Name + " · " + formatHostEndpoint(*host)
	}
}

// Jump labels cannot recursively depend on inventoryLabels: two bastions can
// themselves have the same name, endpoint and different upstream routes.
func (a *App) jumpRouteLabel(ids []int64) string {
	if len(ids) == 0 {
		return a.tr("直连", "Direct")
	}
	var names []string
	for _, id := range ids {
		name := fmt.Sprintf("#%d", id)
		for i := range a.hosts {
			jump := &a.hosts[i]
			if jump.ID != id {
				continue
			}
			name = jump.Name
			if slices.ContainsFunc(a.hosts, func(other store.Host) bool { return other.ID != id && other.Name == jump.Name }) {
				name += fmt.Sprintf(" #%d", id)
			}
			break
		}
		names = append(names, name)
	}
	return strings.Join(names, " / ")
}

func (a *App) sessionName(pane *SessionTab) string {
	if pane == nil {
		return ""
	}
	name := pane.displayName()
	sequence := pane.sequence
	if pane.kind == tabKindLocal {
		if a.isEnglish() {
			name = strings.Replace(name, "本地终端", "Local Terminal", 1)
		}
		if sequence == 0 {
			// Legacy standalone panes can lack both a group and a sequence.
			sequence = 1
			for _, other := range a.tabs {
				if other == pane {
					break
				}
				if sameSessionTarget(pane, other) {
					sequence++
				}
			}
		}
	} else {
		var peers []*store.Host
		for _, other := range a.tabs {
			if other.kind == tabKindSSH && other.host.Name == pane.host.Name && !sameSessionTarget(pane, other) {
				peers = append(peers, &other.host)
			}
		}
		name = a.distinguishHost(&pane.host, peers)
		if pane.tmuxSession != "" {
			name += " · " + pane.tmuxSession
		}
	}
	if sequence > 1 {
		name += fmt.Sprintf(" #%d", sequence)
	}
	return name
}

func (a *App) panePosition(node *terminalPaneLayout, pane *SessionTab) string {
	if node == nil || node.pane != nil {
		return ""
	}
	first := node.first.forPane(pane) != nil
	side, child := a.tr("右", "Right"), node.second
	if first {
		side, child = a.tr("左", "Left"), node.first
	}
	if node.vertical {
		side = a.tr("下", "Bottom")
		if first {
			side = a.tr("上", "Top")
		}
	}
	rest := a.panePosition(child, pane)
	if a.isEnglish() && rest != "" {
		return side + " / " + rest
	}
	return side + rest
}

func (a *App) paneLabel(pane *SessionTab) string {
	label := a.sessionName(pane)
	if pane != nil && pane.workspace != nil && pane.workspace.root.count() > 1 {
		label += " · " + a.panePosition(pane.workspace.root, pane)
	}
	return label
}

func (node *terminalPaneLayout) orderedPanes(panes []*SessionTab) []*SessionTab {
	if node.pane != nil {
		return append(panes, node.pane)
	}
	panes = node.first.orderedPanes(panes)
	return node.second.orderedPanes(panes)
}

func (a *App) revealActiveSession() {
	pane := a.activeSessionTab()
	if pane == nil {
		a.sidebar.page = hostsPage
		a.sidebar.sessionScroll = ui.ScrollState{}
		return
	}
	// Keep a pinned inventory available while switching horizontal tabs.
	if !a.sidebarVisible() {
		a.sidebar.page = sessionsPage
	}
	if pane.workspace != nil {
		pane.workspace.collapsed = false
	}
	a.sidebar.reveal = true
	a.dismissSidebarOverlay()
}

// The toolbar supplies only the identity fields that are outside the viewport.
func (a *App) selectorLabel(pane *SessionTab) string {
	if pane == nil {
		return ""
	}
	if !a.sidebarVisible() || a.sidebar.page != sessionsPage || a.sidebar.visiblePane != pane.id {
		return a.paneLabel(pane)
	}
	if !a.sidebar.nameVisible {
		if a.sidebar.positionVisible {
			return a.sessionName(pane)
		}
		return a.paneLabel(pane)
	}
	if !a.sidebar.positionVisible && pane.workspace != nil {
		return a.panePosition(pane.workspace.root, pane)
	}
	return ""
}

func (a *App) showingSessionTree() bool {
	return a.sidebarVisible() && a.sidebar.page == sessionsPage
}

// Return whether the active tab is fully visible so the selector can supply
// its identity when a horizontal scroll pushes it offscreen.
func (a *App) renderSessionTabs(c *ui.Context, active *SessionTab) bool {
	var activeVisible bool
	ui.ScrollHorizontal(c.Key("session-tabs")).Height(40).MinWidth(0).Shrink(1).Gap(4).
		AlignItems(ui.Center).Scrollbars(false).Children(func() {
		for _, pane := range a.workspaceTabs() {
			row := a.renderSessionTab(c, pane, pane == active)
			if pane == active {
				activeVisible = row.InViewAmount(1)
			}
		}
	})
	return activeVisible
}

func (a *App) renderSessionTab(c *ui.Context, pane *SessionTab, selected bool) ui.Element {
	palette := colors(c)
	id := pane.id
	icon := iconTerminalSVG
	var storage [maxWorkspacePanes]*SessionTab
	members := append(storage[:0], pane)
	if group := pane.workspace; group != nil {
		id = group.id
		if group.root.count() > 1 {
			members = group.root.orderedPanes(storage[:0])
			icon = iconSplitRightSVG
			if group.root.vertical {
				icon = iconSplitDownSVG
			}
		}
	}
	name := a.sessionName(pane)
	caption := name
	if selected && a.hostSearchVisible() && a.sidebar.visibleHostPane == pane.id && name == pane.host.Name && pane.host.Username != "" {
		caption = formatHostEndpoint(pane.host)
	}
	row := ui.Row(c.Key(id)).Height(32).MaxWidth(212).Shrink(0).AlignItems(ui.Center).Gap(3).Padding(0, 5, 0, 10).Radius(8)
	text, glyph := palette.TextMuted, palette.TextMuted
	if selected {
		row.Background(palette.SurfaceBtn)
		text, glyph = palette.TextPrimary, palette.Success
		if a.sidebar.reveal {
			row.ScrollIntoView()
			a.sidebar.reveal = false
		}
	} else if row.Hovered() {
		row.Background(palette.CardBgHover)
		text = palette.TextPrimary
	}
	if pane.status != "connected" {
		glyph = statusDotColor(c, pane.status)
	}
	row.Children(func() {
		switcher := ui.ButtonBase(c.Key("select")).Label(a.tr("切换会话 ", "Switch to ") + name).
			AccessSelected(selected).Height(30).Shrink(1).MinWidth(0).Cursor(ui.CursorPointer).
			Tooltip(strings.TrimSpace(a.paneLabel(pane) + "\n" + pane.statusText))
		switcher.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(7).Shrink(1).MinWidth(0).Children(func() {
				ui.Icon(c, icon).Size(15, 15).TextColor(glyph).Shrink(0)
				ui.Text(c, caption).FontSize(13).FontWeight(500).SingleLine().TruncateMiddle().TextColor(text).Shrink(1)
			})
		})
		switcher.OnClick(func() {
			if !pane.closing && !a.hasOtherBlockingModal(a.activeSessionTab()) {
				a.touchActivity()
				a.focusTerminalPane(pane)
			}
		})
		if !selected || len(members) == 1 || pane.workspace.zoomed != nil {
			a.renderPaneSignals(c, members)
		}
		if selected || row.Hovered() || row.FocusWithin() {
			label := a.trf("关闭会话 %d", "Close session %d", id)
			tip := a.tr("关闭会话", "Close Session")
			if len(members) > 1 {
				tip = a.trf("关闭整组（%d 个窗格）", "Close group (%d panes)", len(members))
			}
			iconToolButtonWithTip(c.Key("close"), iconCloseSVG, label, tip, false, !a.canCloseSessions()).Size(20, 20).
				OnClick(func() {
					if a.canCloseSessions() && !pane.closing {
						a.touchActivity()
						a.closeWorkspaceTab(pane)
					}
				})
		} else {
			ui.Box(c).Size(20, 20)
		}
	})
	return row
}

func (a *App) renderSessionSelector(c *ui.Context, active *SessionTab, label string) {
	palette := colors(c)
	btn := ui.ButtonBase(c.Key("session-selector")).Label(a.tr("会话选择器", "Session Switcher")).
		Tooltip(a.paneLabel(active)).Height(28).MaxWidth(250).Shrink(1).Padding(0, 6).Radius(6).Cursor(ui.CursorPointer)
	if btn.Hovered() {
		btn.Background(palette.SurfaceBtnHover)
	}
	btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(5).Shrink(1).Children(func() {
			if label != "" {
				if env := a.hostEnvSeverity(active); env != envNone {
					ui.Box(c).Size(2, 14).Background(envAccentColor(c, env))
				}
				ui.Text(c, label).SingleLine().TruncateMiddle().FontSize(13).TextColor(palette.TextPrimary).Shrink(1)
			}
			ui.Icon(c, iconChevronDownSVG).Size(14, 14).TextColor(palette.TextSecondary).Shrink(0)
		})
	})
	btn.Menu(func(m *ui.Menu) {
		for _, group := range a.workspaceTabs() {
			panes := []*SessionTab{group}
			if group.workspace != nil {
				panes = group.workspace.root.orderedPanes(panes[:0])
			}
			for _, pane := range panes {
				item := m.Item(a.paneLabel(pane)).ID(strconv.Itoa(pane.id)).Checked(pane == active)
				if item.Chosen() && !a.hasOtherBlockingModal(active) {
					a.touchActivity()
					a.focusTerminalPane(pane)
				}
			}
		}
	})
}

func (a *App) renderSessionTree(c *ui.Context) {
	active := a.activeSessionTab()
	a.sidebar.nameVisible = false
	a.sidebar.positionVisible = false
	if active != nil {
		a.sidebar.visiblePane = active.id
	}
	ui.Scroll(c.Key("session-tree")).Grow(1).Padding(6, 8).TrackScroll(&a.sidebar.sessionScroll).Children(func() {
		for _, pane := range a.workspaceTabs() {
			group := pane.workspace
			if group == nil || group.root.count() == 1 {
				a.renderSessionRow(c, pane, nil, false, active)
				continue
			}
			var storage [maxWorkspacePanes]*SessionTab
			panes := group.root.orderedPanes(storage[:0])
			mixed := slices.ContainsFunc(panes, func(other *SessionTab) bool { return !sameSessionTarget(pane, other) })
			a.renderSessionRow(c, pane, panes, mixed, active)
			if !group.collapsed {
				for _, child := range panes {
					a.renderSessionRow(c, child, nil, mixed, active)
				}
			}
		}
	})
}

func (a *App) renderSessionRow(c *ui.Context, pane *SessionTab, members []*SessionTab, mixed bool, active *SessionTab) {
	palette := colors(c)
	group := pane.workspace
	parent := len(members) > 0
	child := !parent && group != nil && group.root.count() > 1
	selected := pane == active
	rowID := pane.id
	label := a.sessionName(pane)
	action := a.tr("切换会话 ", "Switch to ") + label
	if parent {
		rowID = group.id
		if mixed {
			label = a.tr("分屏", "Split")
			action = a.trf("切换分屏组 %d", "Switch to split group %d", group.id)
		}
	}
	if child {
		label = a.panePosition(group.root, pane)
		if mixed {
			label = a.sessionName(pane) + " · " + label
		}
		action = a.trf("切换窗格 %d %s", "Focus pane %d %s", pane.id, pane.displayName())
	}
	row := ui.Row(c.Key(struct {
		ID    int
		Child bool
	}{rowID, child})).FillWidth().Height(34).Padding(0, 6).Radius(6).AlignItems(ui.Center)
	if child {
		row.Height(28).Padding(0, 6, 0, 24)
	}
	if selected && (!parent || group.collapsed) {
		if c.WindowActive() && (row.FocusWithin() || a.terminalShouldAutoFocus(pane)) {
			row.Background(palette.Selection)
		} else {
			row.Background(palette.SurfaceBtn)
		}
	} else if row.Hovered() {
		row.Background(palette.CardBgHover)
	}
	if selected {
		visible := row.InViewAmount(1)
		if (!child && !mixed) || (child && mixed) {
			a.sidebar.nameVisible = visible
		}
		if !parent {
			a.sidebar.positionVisible = visible
			if a.sidebar.reveal {
				row.ScrollIntoView()
				a.sidebar.reveal = false
			}
		}
	}
	row.Children(func() {
		if parent {
			a.renderGroupChevron(c, group.collapsed, label, func() { group.collapsed = !group.collapsed })
		}
		switcher := ui.ButtonBase(c.Key("switch-session")).Label(action).Height(26).Grow(1).Shrink(1).Cursor(ui.CursorPointer).
			AccessSelected(selected && (!parent || group.collapsed))
		if !parent {
			detail := pane.statusText
			if pane.kind == tabKindSSH && pane.status == "connected" {
				detail = formatHostEndpoint(pane.host)
			}
			switcher.Tooltip(strings.TrimSpace(a.paneLabel(pane) + "\n" + detail))
		}
		switcher.Children(func() {
			ui.Row(c).AlignItems(ui.Center).FillWidth().Gap(7).Children(func() {
				if parent && mixed {
					icon := iconSplitRightSVG
					if group.root.vertical {
						icon = iconSplitDownSVG
					}
					ui.Icon(c, icon).Size(16, 16).TextColor(palette.TextSecondary)
				} else if !parent || group.collapsed {
					if env := a.hostEnvSeverity(pane); env != envNone {
						ui.Box(c).Size(2, 14).Background(envAccentColor(c, env)).Shrink(0)
					}
					ui.Box(c).Size(6, 6).Radius(3).Background(statusDotColor(c, pane.status)).Shrink(0)
				}
				color := palette.TextSecondary
				if selected {
					color = palette.TextPrimary
				}
				ui.Text(c, label).FontSize(13).TextColor(color).SingleLine().TruncateMiddle().Shrink(1)
			})
		})
		if switcher.Clicked() && !a.hasOtherBlockingModal(a.activeSessionTab()) {
			a.touchActivity()
			a.focusTerminalPane(pane)
		}
		if parent {
			if group.collapsed {
				a.renderPaneSignals(c, members)
			}
		} else {
			a.renderPaneSignals(c, []*SessionTab{pane})
		}
		if selected || row.Hovered() || row.FocusWithin() {
			closeLabel := a.trf("关闭会话 %d", "Close session %d", rowID)
			if child {
				closeLabel = a.trf("关闭窗格 %d", "Close pane %d", rowID)
			}
			closeBtn := iconToolButton(c.Key("close"), iconCloseSVG, closeLabel, false, !a.canCloseSessions()).Size(20, 20)
			// Defer removal until the current pass has finished walking this layout.
			closeBtn.OnClick(func() {
				if !a.canCloseSessions() || pane.closing {
					return
				}
				a.touchActivity()
				if child {
					a.closeTabByID(pane.id)
				} else {
					a.closeWorkspaceTab(pane)
				}
			})
		}
	})
}

func (a *App) renderPaneSignals(c *ui.Context, panes []*SessionTab) {
	palette := colors(c)
	var auth, guard, signing, notification, diagnosis *SessionTab
	for _, p := range panes {
		if p != a.activeSessionTab() && diagnosis == nil && p.waitingForAgent() {
			diagnosis = p
		}
		if p.authPrompt != nil && auth == nil {
			auth = p
		}
		if p.guardPrompt != nil && guard == nil {
			guard = p
		}
		if p.hardwareWaiting && signing == nil {
			signing = p
		}
		if p.notifyState == "err" || (p.notifyState != "" && notification == nil) {
			notification = p
		}
	}
	// A collapsed group may be showing a different host from the source of
	// a pending prompt. Its action must focus that exact pane.
	signal := func(source *SessionTab, icon *ui.SVG, label string) {
		if source == nil {
			return
		}
		button := ui.ButtonBase(c.Key(label)).Size(18, 20).Center().Label(label).
			Tooltip(label + " · " + a.paneLabel(source)).Cursor(ui.CursorPointer)
		button.OnClick(func() {
			if !source.closing && !a.hasOtherBlockingModal(a.activeSessionTab()) {
				a.touchActivity()
				a.focusTerminalPane(source)
				if icon == iconAgent && source.waitingForAgent() && (a.aiChat == nil || !a.aiChat.diagnose) {
					a.openAgent()
				}
			}
		}).Children(func() { ui.Icon(c, icon).Size(14, 14).TextColor(palette.Warn) })
	}
	signal(auth, iconKeySVG, a.tr("待认证", "Authentication required"))
	signal(signing, iconFingerprintSVG, a.tr("等待硬件签名", "Waiting for hardware signature"))
	signal(guard, iconShieldLockSVG, a.tr("待确认", "Confirmation required"))
	signal(diagnosis, iconAgent, a.tr("排查等待确认", "Diagnosis needs input"))
	if notification != nil {
		color, tip := palette.AccentText, a.tr("后台有新提醒", "New background notification")
		switch notification.notifyState {
		case "ok":
			color, tip = palette.Success, a.tr("后台长任务已完成", "Background command completed")
		case "err":
			color, tip = palette.DangerDot, a.tr("后台长任务以非零状态退出", "Background command exited non-zero")
		}
		ui.Box(c).Size(6, 6).Radius(3).Background(color).Label(tip).Tooltip(tip + " · " + a.paneLabel(notification))
	}
}
