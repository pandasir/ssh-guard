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
	var groups map[int64]bool
	if a.groupFilter != 0 {
		groups = map[int64]bool{0: a.groupFilter == ungroupedHostFilter}
		parent := a.groupPath(a.groupFilter)
		for _, group := range a.hostGroups {
			if store.GroupContains(parent, group.Name) {
				groups[group.ID] = true
			}
		}
	}
	var out []store.Host
	for _, h := range a.hosts {
		if groups != nil && !groups[h.GroupID] {
			continue
		}
		if a.tagFilter != 0 && !slices.Contains(h.TagIDs, a.tagFilter) {
			continue
		}
		if a.bastionFilter != 0 && !(h.IsJumpServer && h.ID == a.bastionFilter) && !slices.Contains(h.JumpIDs, a.bastionFilter) {
			continue
		}
		if q == "" || strings.Contains(strings.ToLower(h.Name), q) ||
			strings.Contains(strings.ToLower(h.Address), q) ||
			strings.Contains(strings.ToLower(h.Username), q) ||
			strings.Contains(strings.ToLower(h.Notes), q) || len(a.jumpServers[h.ID].visibleAssets(q)) > 0 {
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
	if h.ID == 0 && h.RouteMode == store.RoutePTYJump {
		return h.Address
	}
	if h.Port == 0 || h.Port == 22 {
		return fmt.Sprintf("%s@%s", h.Username, h.Address)
	}
	return fmt.Sprintf("%s@%s:%d", h.Username, h.Address, h.Port)
}

type hostGroupSection struct {
	id    int64
	name  string
	path  string
	depth int
	hosts []store.Host
}

func (a *App) groupPath(id int64) string {
	for _, group := range a.hostGroups {
		if group.ID == id {
			return group.Name
		}
	}
	return ""
}

func (a *App) revealHostGroup(id int64) {
	delete(a.collapsedGroups, id)
	path := a.groupPath(id)
	for _, group := range a.hostGroups {
		if store.GroupContains(group.Name, path) {
			delete(a.collapsedGroups, group.ID)
		}
	}
}

func (a *App) groupHostsForSidebar(hosts []store.Host) []hostGroupSection {
	if len(a.hostGroups) == 0 {
		return []hostGroupSection{{id: 0, hosts: hosts}}
	}
	ids := make(map[string]int64, len(a.hostGroups))
	byGroup := make(map[int64][]store.Host, len(a.hostGroups))
	for _, g := range a.hostGroups {
		ids[g.Name] = g.ID
		byGroup[g.ID] = nil
	}
	children := make(map[int64][]hostGroupSection)
	for _, g := range a.hostGroups {
		section := hostGroupSection{id: g.ID, name: g.Name, path: g.Name}
		var parent int64
		// A legacy label can contain a slash without a parent. Keep its full name.
		if sep := strings.LastIndexByte(g.Name, '/'); sep > 0 && ids[g.Name[:sep]] != 0 {
			parent = ids[g.Name[:sep]]
			section.name = g.Name[sep+1:]
		}
		children[parent] = append(children[parent], section)
	}
	var ungrouped []store.Host
	for _, h := range hosts {
		if _, found := byGroup[h.GroupID]; found {
			byGroup[h.GroupID] = append(byGroup[h.GroupID], h)
		} else {
			ungrouped = append(ungrouped, h)
		}
	}
	var sections []hostGroupSection
	filtered := a.inventoryFiltered()
	var walk func(int64, int)
	walk = func(parent int64, depth int) {
		for _, group := range children[parent] {
			group.hosts = byGroup[group.id]
			group.depth = depth
			start := len(sections)
			sections = append(sections, group)
			if filtered || !a.collapsedGroups[group.id] {
				walk(group.id, depth+1)
			}
			if filtered && len(group.hosts) == 0 && len(sections) == start+1 {
				sections = sections[:start]
			}
		}
	}
	walk(0, 0)
	if len(ungrouped) > 0 || !filtered && len(hosts) > 0 {
		sections = append(sections, hostGroupSection{id: 0, name: a.tr("未分组", "Ungrouped"), hosts: ungrouped})
	}
	return sections
}

func (a *App) hostAuthSummary(h store.Host) string {
	switch {
	case h.AuthType == store.AuthPending:
		return a.tr("待配置凭据", "Credentials pending")
	case h.SSHKeyID != 0:
		return a.tr("共享密钥", "Shared key")
	case h.AuthType == store.AuthPrivateKey:
		return a.tr("公私钥", "Private key")
	case h.AuthType == store.AuthAgent:
		return "SSH Agent"
	case h.AuthType == store.AuthInteractive:
		return a.tr("交互认证", "Interactive")
	default:
		return a.tr("密码", "Password")
	}
}

func (a *App) hostRouteSummary(h store.Host) string {
	var parts []string
	if h.IsJumpServer {
		parts = append(parts, "JumpServer")
	} else if h.IsBastion {
		parts = append(parts, a.tr("跳板机", "Bastion"))
	}
	if h.RouteMode == store.RoutePTYJump {
		parts = append(parts, a.tr("PTY跳板", "PTY Jump"))
	} else if h.RouteMode == store.RouteProxyCommand {
		parts = append(parts, "ProxyCommand")
	}
	if len(h.JumpIDs) > 0 {
		parts = append(parts, a.trf("跳板×%d", "Jump×%d", len(h.JumpIDs)))
	}
	if h.ForwardAgent {
		parts = append(parts, a.tr("Agent转发", "Agent fwd"))
	}
	if h.ProxyKind == store.ProxyHTTP {
		parts = append(parts, a.tr("HTTP代理", "HTTP proxy"))
	} else if h.ProxyKind == store.ProxySOCKS5 {
		parts = append(parts, a.tr("SOCKS5代理", "SOCKS5 proxy"))
	}
	return strings.Join(parts, " · ")
}

func (a *App) buildHostTooltip(h store.Host, authLabel, routeSummary string, tagNames map[int64]string, openCount int) string {
	lines := []string{
		fmt.Sprintf("%s (%s)", h.Name, formatHostEndpoint(h)),
		a.tr("认证: ", "Auth: ") + authLabel,
	}
	if h.GuardEnabled {
		lines = append(lines, a.tr("命令守卫: 已开启", "Command guard: On"))
	}
	if h.RecordingDisabled {
		lines = append(lines, a.tr("会话录制: 已关闭", "Recording: Off"))
	} else {
		lines = append(lines, a.tr("会话录制: 已开启", "Recording: On"))
	}
	if h.RoutePending {
		lines = append(lines, a.tr("状态: 路由待配置", "Status: Route pending"))
	} else if h.KnownHostFP != "" {
		lines = append(lines, a.tr("指纹: 已绑定", "Host key: Trusted"))
	} else {
		lines = append(lines, a.tr("指纹: 待首次验证", "Host key: Untrusted"))
	}
	if routeSummary == "" {
		routeSummary = a.tr("直连", "Direct")
	}
	lines = append(lines, a.tr("路由: ", "Route: ")+routeSummary)
	if len(h.TagIDs) > 0 {
		var tags []string
		for _, tid := range h.TagIDs {
			if name := tagNames[tid]; name != "" {
				tags = append(tags, "#"+name)
			}
		}
		if len(tags) > 0 {
			lines = append(lines, a.tr("标签: ", "Tags: ")+strings.Join(tags, " "))
		}
	}
	if openCount > 0 {
		lines = append(lines, a.trf("活跃会话: %d 个", "Active sessions: %d", openCount))
	}
	return strings.Join(lines, "\n")
}

const (
	sessionsPage = iota
	hostsPage
)

type sidebarState struct {
	page                                        int
	selectedHost                                int64
	selectedHosts                               map[int64]bool
	selectedAsset                               jumpAssetKey
	revealAsset                                 bool
	hostScroll, sessionScroll                   ui.ScrollState
	searchFocused, focusSearch, controlsFocused bool
	togglePressed                               bool
	reveal                                      bool
	visiblePane                                 int
	visibleHostPane                             int
	nameVisible, positionVisible                bool
}

func (a *App) showHostInventory() {
	if !a.unlocked || a.hasOtherBlockingModal(a.activeSessionTab()) {
		return
	}
	if !a.sidebarVisible() {
		a.toggleSidebar()
	}
	a.sidebar.page = hostsPage
	a.requestHostSearchFocus()
}

func (a *App) hostSearchVisible() bool {
	return a.unlocked && a.sidebarVisible() && a.sidebar.page == hostsPage
}

func (a *App) hostSearchFocused() bool {
	return a.hostSearchVisible() && (a.sidebar.searchFocused || a.sidebar.focusSearch)
}

func (a *App) sidebarControlsFocused() bool {
	return a.sidebarVisible() && (a.sidebar.controlsFocused || a.hostSearchFocused())
}

func (a *App) requestHostSearchFocus() {
	a.sidebar.focusSearch = a.hostSearchVisible()
	if a.sidebar.focusSearch {
		a.terminalFocus = nil
	}
}

func (a *App) releaseHostSearchFocus() {
	a.sidebar.searchFocused = false
	a.sidebar.focusSearch = false
	a.sidebar.controlsFocused = false
}

func (a *App) renderSidebar(c *ui.Context) {
	palette := colors(c)
	column := ui.Column(c.Key("navigation")).Fill().Background(palette.SidebarBg)
	a.sidebar.controlsFocused = column.FocusWithin()
	column.Children(func() {
		if len(a.tabs) == 0 {
			a.sidebar.page = hostsPage
		}
		ui.Row(c).Height(44).Padding(0, 9).AlignItems(ui.Center).Children(func() {
			pages := [...]struct {
				id    int
				title string
				icon  *ui.SVG
			}{
				{hostsPage, a.tr("主机", "Hosts"), iconRailHostsSVG},
				{sessionsPage, a.tr("会话", "Sessions"), iconRailTerminalSVG},
			}
			nav := ui.SegmentedBase(c.Key("navigation-pages"), &a.sidebar.page, len(pages))
			nav.Track.Label(a.tr("侧边栏", "Sidebar")).Height(30).Padding(2).Gap(2).AlignItems(ui.Stretch).
				Radius(8).Background(palette.InputBg).Children(func() {
				for _, page := range pages {
					seg := nav.Segment(page.id).Label(page.title).Radius(6).Cursor(ui.CursorPointer)
					color := palette.TextMuted
					switch {
					case page.id == sessionsPage && len(a.tabs) == 0:
						applyDisabledButton(seg, true)
					case page.id == a.sidebar.page:
						seg.Background(palette.SurfaceBtnHover)
						color = palette.TextPrimary
					case seg.Hovered():
						color = palette.TextPrimary
					}
					seg.Children(func() {
						ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, page.icon).Size(14, 14).TextColor(color)
							ui.Text(c, page.title).SingleLine().FontSize(12).FontWeight(500).TextColor(color)
						})
					})
				}
			}).FillEqually()
			if nav.Track.Changed() {
				a.touchActivity()
			}
		})
		if a.sidebar.page == hostsPage {
			a.renderHostInventory(c)
		} else {
			a.sidebar.searchFocused = false
			a.sidebar.focusSearch = false
			a.renderSessionTree(c)
		}
	})
}

func (a *App) sidebarMenu(m *ui.Menu) {
	if !a.unlocked || a.hasOtherBlockingModal(a.activeSessionTab()) {
		return
	}
	if m.Item(a.tr("终端偏好设置…", "Terminal Preferences…")).Chosen() {
		a.openTerminalPrefsModal()
	}
	if m.Item(a.tr("AI 设置…", "AI Settings…")).Chosen() {
		a.openAISettings()
	}
	if m.Item(a.tr("SSH 密钥库", "SSH Key Library")).Chosen() {
		a.openSSHKeyEditor()
	}
	m.Separator()
	if m.Item(a.tr("录像", "Recordings")).Chosen() {
		a.openRecordingsModal()
	}
	if m.Item(a.tr("审计", "Audit")).Chosen() {
		a.openAuditModal()
	}
	if m.Item(a.tr("数据目录", "Data Directory")).Chosen() {
		a.openDataDirAsync()
	}
}

var iconInventoryFilter = workspaceIcon(`<path d="M3 6h18M6 12h12M9 18h6"/>`)

// Use the entire inventory for disambiguation. Filtering a namesake out of
// the sidebar must not change the label used in the command palette.
func (a *App) inventoryLabels() map[int64]string {
	byName := make(map[string][]*store.Host)
	for i := range a.hosts {
		host := &a.hosts[i]
		byName[host.Name] = append(byName[host.Name], host)
	}
	labels := make(map[int64]string, len(a.hosts))
	for _, group := range byName {
		for _, host := range group {
			var peers []*store.Host
			for _, other := range group {
				if other.ID != host.ID {
					peers = append(peers, other)
				}
			}
			labels[host.ID] = a.distinguishHost(host, peers)
		}
	}
	return labels
}

func (a *App) renderHostInventory(c *ui.Context) {
	a.sidebar.visibleHostPane = 0
	filtered := a.inventoryFiltered()
	ui.Row(c).Padding(2, 9, 6, 9).Gap(3).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Grow(1).Shrink(1).Children(func() {
			hint := a.tr("搜索主机", "Search hosts")
			field := ui.SearchField(c.Key("host-search"), &a.hostQuery).Height(29).Label(hint).Placeholder(hint).
				Tooltip(a.tr("搜索名称、IP、用户名、备注或堡垒机资产", "Search names, IPs, users, notes or bastion assets")).Background(colors(c).InputBg).Radius(7)
			if a.sidebar.focusSearch {
				field.Focus()
				a.sidebar.focusSearch = false
			}
			a.sidebar.searchFocused = field.Focused()
			if field.Changed() {
				a.touchActivity()
			}
		})
		if filtered {
			if iconToolButton(c.Key("reset-host-filters"), iconCloseSVG, a.tr("重置筛选", "Reset Filters"), false).Size(21, 24).Clicked() {
				a.resetInventoryFilters()
			}
		}
		iconToolButton(c.Key("host-filters"), iconInventoryFilter, a.tr("筛选主机", "Filter Hosts"), filtered).Menu(a.inventoryFilterMenu)
		if iconToolButton(c.Key("add-host"), iconPlusSVG, a.tr("添加主机", "Add Host"), false).Clicked() {
			a.touchActivity()
			a.openAddHostModal()
		}
	})

	hosts := a.filteredHosts()
	if a.sidebar.selectedHosts != nil {
		a.renderHostSelection(c, hosts)
	}
	tags := make(map[int64]string, len(a.hostTags))
	for _, tag := range a.hostTags {
		tags[tag.ID] = tag.Name
	}
	labels := a.inventoryLabels()
	ui.Scroll(c.Key("host-scroll")).Grow(1).Padding(2, 8, 8, 8).TrackScroll(&a.sidebar.hostScroll).Children(func() {
		if len(hosts) == 0 && a.inventoryFiltered() {
			ui.Box(c).Padding(18, 4).Center().Children(func() {
				ui.Text(c, a.tr("未找到匹配的主机", "No matching hosts")).FontSize(12).TextColor(colors(c).TextMuted)
			})
		}
		query := strings.ToLower(strings.TrimSpace(a.hostQuery))
		if a.sidebar.selectedHosts == nil {
			a.renderJumpFavorites(c, hosts, labels, query)
		}
		for _, section := range a.groupHostsForSidebar(hosts) {
			if len(a.hostGroups) > 0 {
				collapsed := !filtered && a.collapsedGroups[section.id]
				a.renderHostGroup(c, section, collapsed, filtered)
				if collapsed {
					continue
				}
			}
			for _, h := range section.hosts {
				a.renderCompactHostRow(c, h, labels[h.ID], tags, section.depth)
				if tree := a.jumpServers[h.ID]; tree != nil && a.sidebar.selectedHosts == nil && (tree.expanded || query != "") {
					ui.Column(c.Key(tree)).FillWidth().Children(func() {
						a.renderJumpAssets(c, tree, query)
					})
				}
			}
		}
	})
}

func (a *App) renderGroupChevron(c *ui.Context, collapsed bool, label string, toggle func()) {
	icon, action := iconChevronDownSVG, a.tr("折叠 ", "Collapse ")
	if collapsed {
		icon, action = iconChevronRightSVG, a.tr("展开 ", "Expand ")
	}
	if iconToolButton(c.Key("toggle-group"), icon, action+label, false).Size(20, 20).Expanded(!collapsed).Clicked() {
		a.touchActivity()
		toggle()
	}
}

func (a *App) renderHostGroup(c *ui.Context, section hostGroupSection, collapsed, filtered bool) {
	indent := float32(min(section.depth, 6) * 12)
	row := ui.ButtonBase(c.Key(fmt.Sprintf("group-%d", section.id))).Height(30).FillWidth().Padding(0, 6, 0, 6+indent).Radius(6)
	palette := colors(c)
	if !filtered {
		action := a.tr("折叠分组 ", "Collapse group ")
		if collapsed {
			action = a.tr("展开分组 ", "Expand group ")
		}
		row.Label(action + section.name).Expanded(!collapsed).Cursor(ui.CursorPointer)
		if row.Hovered() {
			row.Background(palette.CardBgHover)
		}
		if row.Clicked() {
			a.touchActivity()
			if a.collapsedGroups == nil {
				a.collapsedGroups = make(map[int64]bool)
			}
			a.collapsedGroups[section.id] = !collapsed
		}
	}
	if section.id >= 0 {
		a.hostGroupActions(row, section, palette.Selection)
	}
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			if !filtered {
				icon := iconChevronDownSVG
				if collapsed {
					icon = iconChevronRightSVG
				}
				ui.Icon(c, icon).Size(12, 12).TextColor(palette.TextMuted)
			}
			ui.Text(c, section.name).FontSize(11).FontWeight(600).SingleLine().TextColor(palette.TextMuted).Shrink(1)
		})
	})
}

func styleInventoryRow(c *ui.Context, row ui.Element, selected bool) {
	palette := colors(c)
	switch {
	case selected && c.WindowActive():
		row.Background(palette.Selection)
	case selected:
		row.Background(palette.SurfaceBtn)
	case row.Hovered():
		row.Background(palette.CardBgHover)
	}
}

func (a *App) renderCompactHostRow(c *ui.Context, h store.Host, label string, tags map[int64]string, depth int) {
	count := a.openTabCountForHost(h.ID)
	auth := a.hostAuthSummary(h)
	details := a.buildHostTooltip(h, auth, a.hostRouteSummary(h), tags, count)
	canConnect := canConnectHost(&h)
	menu := func(m *ui.Menu) { a.hostRowMenu(m, h, canConnect, details) }
	selected := a.sidebar.selectedHost == h.ID
	tree := a.jumpServers[h.ID]
	indent := float32(min(depth, 6) * 12)
	row := ui.Row(c.Key(h.ID)).FillWidth().Height(34).Padding(0, 6, 0, 6+indent).Radius(7).AlignItems(ui.Center).ContextMenu(menu)
	connected := false
	if count > 0 {
		// A saved host can have a different address or route from an older tab.
		target := &SessionTab{kind: tabKindSSH, host: h}
		if active := a.activeSessionTab(); active != nil && sameSessionTarget(active, target) {
			if row.InViewAmount(1) {
				a.sidebar.visibleHostPane = active.id
			}
			if a.sidebar.selectedHost == 0 && a.sidebar.selectedAsset.bastionID == 0 {
				selected = true
			}
		}
		connected = slices.ContainsFunc(a.tabs, func(tab *SessionTab) bool {
			return tab.status == "connected" && !tab.closing && sameSessionTarget(tab, target)
		})
	}
	if tree != nil && tree.reveal {
		row.ScrollIntoView()
		tree.reveal = false
	}
	if a.sidebar.selectedHosts != nil {
		selected = a.sidebar.selectedHosts[h.ID]
	}
	styleInventoryRow(c, row, selected)
	palette := colors(c)
	row.Children(func() {
		if a.sidebar.selectedHosts != nil {
			checked := selected
			if ui.Checkbox(c.Key("select"), &checked, "").Label(a.tr("勾选 ", "Include ") + label).Changed() {
				a.toggleHostSelection(h.ID)
			}
		} else if tree != nil && strings.TrimSpace(a.hostQuery) == "" {
			a.renderGroupChevron(c, !tree.expanded, label, func() {
				tree.expanded = !tree.expanded
				if tree.expanded && !tree.loaded && canConnect {
					a.refreshJumpServer(tree)
				} else if !tree.expanded {
					a.cancelJumpServerLoad(tree)
				}
			})
		}
		host := ui.ButtonBase(c.Key("host")).Label(a.tr("选择主机 ", "Select host ") + label).AccessSelected(selected).
			Height(32).Grow(1).Shrink(1).Tooltip(details).Cursor(ui.CursorPointer).Drag(inventoryDrag{hostID: h.ID})
		host.Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				glyph, color := iconRailHostsSVG, palette.TextSecondary
				if h.IsBastion || h.IsJumpServer {
					glyph = iconJumpSVG
				}
				if selected {
					color = palette.AccentText
				}
				ui.Icon(c, glyph).Size(16, 16).TextColor(color).Shrink(0)
				ui.Text(c, label).FontSize(13).TextColor(palette.TextPrimary).SingleLine().TruncateMiddle().Shrink(1)
			})
		})
		if host.Clicked() {
			a.touchActivity()
			if a.sidebar.selectedHosts != nil || host.ClickModifiers()&(ui.Super|ui.Ctrl) != 0 {
				a.toggleHostSelection(h.ID)
			} else {
				a.sidebar.selectedHost = h.ID
				a.sidebar.selectedAsset = jumpAssetKey{}
			}
		}
		if host.DoubleClicked() && canConnect && a.sidebar.selectedHosts == nil {
			a.connectHost(h.ID)
		}
		if h.RoutePending {
			tip := a.tr("路由待配置", "Route pending")
			ui.Icon(c, iconJumpSVG).Size(14, 14).TextColor(palette.Warn).Tooltip(tip).Label(tip)
		}
		if h.AuthType == store.AuthPending {
			ui.Icon(c, iconKeySVG).Size(14, 14).TextColor(palette.Warn).Tooltip(auth).Label(auth)
		}
		if row.Hovered() || row.FocusWithin() || a.sidebar.selectedHost == h.ID {
			iconToolButton(c.Key("host-more"), iconMoreSVG, a.tr("更多操作 ", "More actions for ")+label, false).Size(22, 22).Menu(menu)
		} else if connected {
			ui.Box(c).Size(6, 6).Radius(3).Background(palette.Success).Shrink(0).Tooltip(a.tr("已连接", "Connected"))
		}
	})
}

func (a *App) hostRowMenu(m *ui.Menu, h store.Host, canConnect bool, details string) {
	if !a.unlocked || a.hasOtherBlockingModal(a.activeSessionTab()) {
		return
	}
	connect := a.tr("连接", "Connect")
	if h.IsJumpServer {
		connect = a.tr("打开堡垒机终端", "Open Bastion Terminal")
	}
	if m.Item(connect).Disabled(!canConnect).Chosen() {
		a.connectHost(h.ID)
	}
	if a.canSplitActiveSSH() {
		if m.Item(a.tr("在右侧分屏打开", "Split Right")).Disabled(!canConnect).Chosen() {
			a.splitTerminalPane(a.activeSessionTab(), h.ID, false)
		}
		if m.Item(a.tr("在下方分屏打开", "Split Down")).Disabled(!canConnect).Chosen() {
			a.splitTerminalPane(a.activeSessionTab(), h.ID, true)
		}
	}
	m.Submenu(a.tr("详情", "Details"), func(sub *ui.Menu) {
		for _, line := range strings.Split(details, "\n") {
			sub.Item(line).Disabled(true)
		}
	})
	if m.Item(a.tr("编辑", "Edit")).Chosen() {
		a.touchActivity()
		a.openEditHostModal(h)
	}
	if h.KnownHostFP != "" && (a.aiEnabled || a.hasStoredHostMemory(h.ID)) {
		if m.Item(a.tr("主机记忆", "Host memory")).Chosen() {
			a.openHostMemory(h, nil, nil)
		}
	}
	if m.Item(a.tr("多选主机", "Select Multiple Hosts")).Checked(a.sidebar.selectedHosts[h.ID]).Chosen() {
		a.toggleHostSelection(h.ID)
	}
	if tree := a.jumpServers[h.ID]; tree != nil {
		m.Separator()
		if m.Item(a.tr("刷新资产", "Refresh Assets")).Disabled(!canConnect || tree.load != nil).Chosen() {
			a.refreshJumpServer(tree)
		}
		if m.Item(a.tr("手动添加资产", "Add Asset Manually")).Disabled(!canConnect).Chosen() {
			a.openJumpAssetEditor(tree, jumpAssetRow{})
		}
	} else if h.IsBastion {
		m.Separator()
		if m.Item(a.tr("查看下属目标", "View Targets")).Checked(a.bastionFilter == h.ID).Chosen() {
			a.touchActivity()
			if a.bastionFilter == h.ID {
				a.bastionFilter = 0
			} else {
				a.bastionFilter = h.ID
			}
		}
		if m.Item(a.tr("临时直连", "Quick Jump")).Disabled(!canConnect).Chosen() {
			a.openQuickJumpModal(h.ID)
		}
	}
	m.Separator()
	if m.Item(a.tr("删除", "Delete")).Danger().Chosen() {
		a.touchActivity()
		a.deleteTarget = &h
		a.deleteAsk = true
	}
}
