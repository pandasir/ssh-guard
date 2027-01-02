package desktopui

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"
)

const maxPaletteResults = 50

type commandPaletteState struct {
	open           bool
	query          string
	selectedID     string
	focusInput     bool
	source         *SessionTab
	fromHostSearch bool
	fromFiles      *remoteFilePanel
	aiSelection    string
}

type paletteItem struct {
	id       string
	category string
	title    string
	subtitle string
	shortcut string
	keywords string
	hostID   int64
	pane     *SessionTab
	run      func()
}

func (a *App) canOpenPalette() bool {
	return a.unlocked && !a.hasBlockingDialog(a.activeSessionTab())
}

func (a *App) openCommandPalette() {
	if !a.canOpenPalette() || a.commandPalette != nil {
		return
	}
	a.touchActivity()
	active := a.activeSessionTab()
	p := &commandPaletteState{
		open:           true,
		focusInput:     true,
		source:         active,
		fromHostSearch: a.hostSearchFocused(),
	}
	if a.canAttachTerminal(active) {
		p.aiSelection = selectionID(active, terminalSelection(active.term))
	}
	if active != nil && active.remoteFiles.keyboardFocused() {
		p.fromFiles = active.remoteFiles
		p.fromFiles.releaseKeyboardFocus()
	}
	a.releaseHostSearchFocus()
	a.closeTerminalFind()
	a.terminalFocus = nil
	a.commandPalette = p
}

func (a *App) toggleCommandPalette() {
	if a.commandPalette != nil {
		a.closeCommandPalette()
		return
	}
	a.openCommandPalette()
}

func (a *App) closeCommandPalette() {
	p := a.commandPalette
	a.commandPalette = nil
	if p == nil || !a.canOpenPalette() {
		return
	}
	active := a.activeSessionTab()
	switch {
	case p.fromHostSearch && a.hostSearchVisible():
		a.requestHostSearchFocus()
	case p.fromFiles != nil && active == p.source && active != nil && active.remoteFiles == p.fromFiles:
		p.fromFiles.requestListFocus()
	case active != nil && a.terminalShouldAutoFocus(active):
		a.terminalFocus = active.term
	}
}

func (a *App) collectPaletteItems() []paletteItem {
	var items []paletteItem
	active := a.activeSessionTab()
	groupNames := make(map[int64]string, len(a.hostGroups))
	for _, g := range a.hostGroups {
		groupNames[g.ID] = g.Name
	}
	tagNames := make(map[int64]string, len(a.hostTags))
	for _, t := range a.hostTags {
		tagNames[t.ID] = t.Name
	}

	// 1. Open sessions / panes
	for _, pane := range a.tabs {
		if pane == nil || pane.closing {
			continue
		}
		detail := pane.statusText
		if pane.kind == tabKindSSH && detail == "" {
			detail = formatHostEndpoint(pane.host)
		}
		items = append(items, paletteItem{
			id:       fmt.Sprintf("tab:%d", pane.id),
			category: a.tr("切换", "Switch"),
			title:    a.paneLabel(pane),
			subtitle: detail,
			keywords: strings.Join([]string{"session", "tab", "pane", "switch", "切换", "会话", pane.host.Name, pane.host.Address, pane.host.Username}, " "),
			hostID:   pane.host.ID,
			pane:     pane,
			run:      func() { a.focusTerminalPane(pane) },
		})
	}

	// 2. Saved hosts
	labels := a.inventoryLabels()
	for _, host := range a.hosts {
		if !canConnectHost(&host) {
			continue
		}
		kwParts := []string{"host", "ssh", "connect", "连接", "主机", host.Name, host.Address, host.Username}
		sub := formatHostEndpoint(host)
		if g := groupNames[host.GroupID]; g != "" {
			kwParts = append(kwParts, g)
			sub = g + " · " + sub
		}
		for _, tid := range host.TagIDs {
			if tn := tagNames[tid]; tn != "" {
				kwParts = append(kwParts, tn)
			}
		}
		items = append(items, paletteItem{
			id:       fmt.Sprintf("host:%d", host.ID),
			category: a.tr("新建连接", "New Connection"),
			hostID:   host.ID,
			title:    labels[host.ID],
			subtitle: sub,
			keywords: strings.Join(kwParts, " "),
			run: func() {
				a.connectHost(host.ID)
			},
		})
	}

	// 3. Actions
	actionCat := a.tr("操作", "Action")
	if canManageTmux(active) {
		items = append(items, paletteItem{
			id: "action:tmux", category: actionCat, title: a.tr("tmux 会话", "tmux Sessions"),
			keywords: "tmux attach detach 恢复 分离 接入", run: a.openTmuxDialog,
		})
	}
	items = append(items,
		paletteItem{
			id:       "action:new_local",
			category: actionCat,
			title:    a.tr("新建本地终端", "New Local Terminal"),
			shortcut: a.paletteShortcut("⌘T", "Ctrl+Shift+T"),
			keywords: "new local terminal shell 新建 本地 终端",
			run:      a.openLocalTerminal,
		},
		paletteItem{
			id:       "action:workspaces",
			category: actionCat,
			title:    a.tr("工作区", "Workspaces"),
			keywords: "workspace save restore layout 保存 恢复 布局",
			run:      a.openWorkspaces,
		},
		paletteItem{
			id:       "action:quick_connect",
			category: actionCat,
			title:    a.tr("快速连接", "Quick Connect"),
			shortcut: a.paletteShortcut("⌘⇧O", "Ctrl+Shift+O"),
			keywords: "ssh quick connect direct 临时 直连 快连",
			run:      func() { a.openQuickConnection(0, "") },
		},
		paletteItem{
			id:       "action:new_host",
			category: actionCat,
			title:    a.tr("新建 SSH 主机", "New SSH Host"),
			shortcut: a.paletteShortcut("⌘N", "Ctrl+Shift+N"),
			keywords: "new add host ssh 新建 添加 主机",
			run:      a.openAddHostModal,
		},
		paletteItem{
			id: "action:import_clients", category: actionCat, title: a.tr("从其他客户端导入", "Import from Other Clients"),
			keywords: "xshell finalshell securecrt putty mobaxterm tabby windterm 导入", run: a.openClientImport,
		},
		paletteItem{
			id: "action:background_tunnels", category: actionCat, title: a.tr("后台隧道", "Background Tunnels"),
			keywords: "tunnel port forward socks 后台 转发 隧道", run: a.openTunnelManager,
		},
		paletteItem{
			id: "action:run_script", category: actionCat, title: a.tr("批量执行", "Run on Hosts"),
			keywords: "script snippets batch 批量 执行 脚本 片段", run: a.openScriptPanel,
		},
	)
	if len(a.connectableBastions()) > 0 {
		items = append(items, paletteItem{
			id:       "action:quick_jump",
			category: actionCat,
			title:    a.tr("跳板临时直连", "Quick Jump"),
			shortcut: a.paletteShortcut("⌘⇧J", "Ctrl+Shift+J"),
			keywords: "quick jump bastion ephemeral 跳板 堡垒机 临时 直连",
			run:      func() { a.openQuickJumpModal(0) },
		})
	}
	if active != nil && !active.closing && (active.status == "idle" || active.status == "error") {
		items = append(items, paletteItem{
			id:       "action:reconnect",
			category: actionCat,
			title:    a.tr("重连 / 重启当前会话", "Reconnect / Restart Session"),
			shortcut: a.paletteShortcut("⌘R", "Ctrl+Shift+R"),
			keywords: "reconnect restart 重连 重启 会话",
			run:      a.reconnectOrRestartActiveTab,
		})
	}
	if active != nil && active.autoReconnecting {
		items = append(items, paletteItem{
			id:       "action:cancel_reconnect",
			category: actionCat,
			title:    a.tr("取消自动重连", "Cancel Auto-Reconnect"),
			keywords: "cancel stop auto reconnect 取消 自动重连",
			run:      func() { a.cancelAutoReconnectByUser(active) },
		})
	}
	if a.canSplitActiveSSH() {
		items = append(items,
			paletteItem{
				id:       "action:split_right",
				category: actionCat,
				title:    a.tr("向右分屏", "Split Right"),
				shortcut: a.paletteShortcut("⌘D", "Ctrl+Shift+D"),
				keywords: "split right horizontal pane 左右 分屏 向右",
				run: func() {
					if cur := a.activeSessionTab(); cur != nil && a.canSplitActiveSSH() {
						a.splitTerminalPane(cur, cur.host.ID, false)
					}
				},
			},
			paletteItem{
				id:       "action:split_down",
				category: actionCat,
				title:    a.tr("向下分屏", "Split Down"),
				shortcut: a.paletteShortcut("⌘⇧D", "Ctrl+Alt+D"),
				keywords: "split down vertical pane 上下 分屏 向下",
				run: func() {
					if cur := a.activeSessionTab(); cur != nil && a.canSplitActiveSSH() {
						a.splitTerminalPane(cur, cur.host.ID, true)
					}
				},
			},
		)
	}
	if a.canToggleSyncInput() {
		title := a.tr("开启多窗格同步输入", "Enable Sync Input")
		if a.isSyncInputActive() {
			title = a.tr("关闭多窗格同步输入", "Disable Sync Input")
		}
		items = append(items, paletteItem{
			id:       "action:sync_input",
			category: actionCat,
			title:    title,
			shortcut: a.paletteShortcut("⌘⇧I", "Ctrl+Shift+I"),
			keywords: "sync broadcast input panes 同步 输入 广播 多窗格",
			run:      a.toggleWorkspaceSyncInput,
		})
	}
	if a.canZoomActivePane() {
		title := a.tr("缩放当前窗格", "Zoom Active Pane")
		if a.isActivePaneZoomed() {
			title = a.tr("还原分屏布局", "Unzoom Pane")
		}
		items = append(items, paletteItem{
			id:       "action:pane_zoom",
			category: actionCat,
			title:    title,
			shortcut: a.paletteShortcut("⌘⇧↵", "Ctrl+Shift+Enter"),
			keywords: "zoom pane maximize restore 缩放 还原 窗格",
			run:      a.toggleWorkspacePaneZoom,
		})
	}
	if active != nil {
		items = append(items, paletteItem{
			id:       "action:transfers",
			category: actionCat,
			title:    a.tr("传输队列", "Transfer Queue"),
			keywords: "sftp transfers jobs pause resume 文件 任务 暂停 续传",
			run:      a.openTransferQueue,
		})
	}
	if supportsHistory(active) {
		items = append(items, paletteItem{
			id:       "action:history",
			category: actionCat,
			title:    a.tr("命令历史", "Command History"),
			keywords: "history commands completion 历史命令 自动补全",
			run:      a.openHistory,
		})
	}
	if canMonitor(active) {
		items = append(items, paletteItem{
			id:       "action:monitor",
			category: actionCat,
			title:    a.monitorLabel(),
			keywords: "monitor cpu ram memory network disk process 监控 资源 内存 磁盘 进程",
			run:      func() { a.toggleMonitor(active) },
		})
	}
	if active.supportsSSHChannels() && (active.status == "connected" || active.remoteFiles != nil) {
		items = append(items, paletteItem{
			id:       "action:sftp",
			category: actionCat,
			title:    a.tr("切换远程文件面板 (SFTP)", "Toggle SFTP File Drawer"),
			keywords: "sftp file drawer remote 远程 文件 抽屉",
			run: func() {
				if cur := a.activeSessionTab(); cur != nil {
					a.toggleRemoteFiles(cur)
				}
			},
		})
	}
	if active.supportsSSHChannels() && active.status == "connected" {
		items = append(items, paletteItem{
			id:       "action:forwards",
			category: actionCat,
			title:    a.tr("端口转发", "Port Forwarding"),
			keywords: "port forward tunnel socks 端口 转发 隧道",
			run: func() {
				if cur := a.activeSessionTab(); cur != nil {
					a.openForwardPanel(cur)
				}
			},
		})
	}
	if active != nil {
		items = append(items,
			paletteItem{
				id:       "action:snippets",
				category: actionCat,
				title:    a.tr("命令片段", "Snippets"),
				shortcut: a.paletteShortcut("⌘⇧P", "Ctrl+Shift+P"),
				keywords: "snippet command 命令 片段",
				run:      a.openSnippetPanel,
			},
			paletteItem{
				id:       "action:find",
				category: actionCat,
				title:    a.tr("查找终端内容", "Find in Terminal"),
				shortcut: a.paletteShortcut("⌘F", "Ctrl+Shift+F"),
				keywords: "find search terminal 查找 搜索 终端",
				run:      a.openTerminalFind,
			},
			paletteItem{
				id:       "action:highlight",
				category: actionCat,
				title:    a.tr("切换当前窗格语法高亮", "Toggle Syntax Highlighting"),
				shortcut: a.paletteShortcut("⌘⇧H", "Ctrl+Shift+H"),
				keywords: "syntax highlight 语法 高亮 切换",
				run:      a.toggleActiveTabHighlight,
			},
			paletteItem{
				id:       "action:clear_screen",
				category: actionCat,
				title:    a.tr("清屏", "Clear Screen"),
				shortcut: a.paletteShortcut("⌘⇧K", "Ctrl+Alt+K"),
				keywords: "clear screen 清屏",
				run:      a.clearActiveTerminalScreen,
			},
		)
	}
	if live := a.activeRecordingSession(); live != nil {
		title := a.tr("暂停当前会话录制", "Pause Session Recording")
		if live.RecordingPaused() {
			title = a.tr("恢复当前会话录制", "Resume Session Recording")
		}
		items = append(items, paletteItem{
			id:       "action:record_toggle",
			category: actionCat,
			title:    title,
			keywords: "record pause resume 录制 暂停 恢复",
			run:      a.toggleActiveRecording,
		})
	}

	items = a.appendAIPaletteItems(items, active)
	items = a.appendDiagnosisHints(items, active, actionCat)
	if a.canDiagnose(active) {
		items = append(items, paletteItem{id: "action:agent", category: actionCat, title: a.tr("AI 排查", "AI Diagnosis"), keywords: "ai agent diagnose troubleshoot 单机 排障 任务", run: a.openAgent})
	}
	if a.canUseTerminalAI(active) {
		items = append(items, paletteItem{id: "action:ai_chat", category: actionCat, title: a.tr("AI 对话", "AI Chat"), keywords: "ai chat conversation 上下文 追问", run: a.toggleAIChat})
	}
	nextLang, langTitle := LangEn, a.tr("切换界面语言为 English", "Switch Language to English")
	if a.isEnglish() {
		nextLang, langTitle = LangZhCN, "Switch Language to 简体中文"
	}
	items = append(items,
		paletteItem{
			id:       "action:toggle_sidebar",
			category: actionCat,
			title:    a.tr("切换侧边栏", "Toggle Sidebar"),
			shortcut: a.paletteShortcut("⌘B", "Ctrl+Shift+B"),
			keywords: "sidebar toggle host 侧边栏 显示 隐藏",
			run:      a.toggleSidebar,
		},
		paletteItem{
			id:       "action:term_prefs",
			category: actionCat,
			title:    a.tr("终端偏好设置", "Terminal Preferences"),
			keywords: "preferences settings font theme 偏好 设置 字体 主题",
			run:      a.openTerminalPrefsModal,
		},
		paletteItem{
			id:       "action:switch_lang",
			category: actionCat,
			title:    langTitle,
			keywords: "language english chinese zh en 语言 英文 中文",
			run:      func() { a.setLanguage(nextLang) },
		},
		paletteItem{
			id:       "action:ssh_keys",
			category: actionCat,
			title:    a.tr("SSH 密钥库", "SSH Key Library"),
			keywords: "ssh key library certificate 密钥 证书",
			run:      a.openSSHKeyEditor,
		},
		paletteItem{
			id:       "action:guard_rules",
			category: actionCat,
			title:    a.tr("命令守卫规则", "Command Guard Rules"),
			keywords: "guard rules safety 命令 守卫 规则",
			run:      a.openGuardRules,
		},
		paletteItem{
			id:       "action:recordings",
			category: actionCat,
			title:    a.tr("会话录像列表", "Session Recordings"),
			shortcut: a.paletteShortcut("⌘⇧R", "Ctrl+Alt+R"),
			keywords: "recordings replay cast 录像 回放",
			run:      a.openRecordingsModal,
		},
		paletteItem{
			id:       "action:audit_logs",
			category: actionCat,
			title:    a.tr("安全审计日志", "Audit Logs"),
			shortcut: a.paletteShortcut("⌘⇧A", "Ctrl+Shift+A"),
			keywords: "audit log security 审计 日志 安全",
			run:      a.openAuditModal,
		},
		paletteItem{
			id:       "action:lock_vault",
			category: actionCat,
			title:    a.tr("锁定凭证库", "Lock Vault"),
			shortcut: a.paletteShortcut("⌘⇧L", "Ctrl+Shift+L"),
			keywords: "lock vault 锁定 保险库 凭证库",
			run:      func() { a.LockVault("") },
		},
	)
	for _, saved := range a.workspaces {
		items = append(items, paletteItem{
			id:       fmt.Sprintf("workspace:%d", saved.ID),
			category: actionCat,
			title:    a.trf("恢复工作区 %s", "Restore Workspace %s", saved.Name),
			keywords: "workspace restore 工作区 恢复",
			run:      func() { a.restoreWorkspace(saved) },
		})
	}
	return items
}

type scoredPaletteItem struct {
	item  paletteItem
	score int
	order int
}

func scoreField(field, query string) int {
	if field == "" {
		return 0
	}
	lower := strings.ToLower(field)
	if strings.HasPrefix(lower, query) {
		return 100
	}
	if idx := strings.Index(lower, query); idx >= 0 {
		if idx > 0 && (unicode.IsPunct(rune(lower[idx-1])) || lower[idx-1] == ' ') {
			return 75
		}
		return 55
	}
	// Subsequence match
	qi := 0
	qr := []rune(query)
	for _, r := range lower {
		if r == qr[qi] {
			qi++
			if qi == len(qr) {
				return 20
			}
		}
	}
	return 0
}

func filterPaletteItems(items []paletteItem, query string) []paletteItem {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		if len(items) > maxPaletteResults {
			return items[:maxPaletteResults]
		}
		return items
	}
	var scored []scoredPaletteItem
	hostScores := make(map[int64]int)
	for i, it := range items {
		best := max(
			scoreField(it.title, q)*2,
			scoreField(it.subtitle, q),
			scoreField(it.keywords, q),
			scoreField(it.category, q),
		)
		if it.hostID != 0 && it.pane == nil {
			hostScores[it.hostID] = best
		}
		if best > 0 {
			scored = append(scored, scoredPaletteItem{item: it, score: best, order: i})
		}
	}
	// A position suffix or a username prefix can lower a pane's match score.
	// Keep the existing session ahead of its matching saved host on a tie.
	for i, match := range scored {
		if match.item.pane != nil {
			scored[i].score = max(match.score, hostScores[match.item.hostID])
		}
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].order < scored[j].order
	})
	limit := min(len(scored), maxPaletteResults)
	out := make([]paletteItem, limit)
	for i := 0; i < limit; i++ {
		out[i] = scored[i].item
	}
	return out
}

func (a *App) executePaletteItem(item paletteItem) {
	p := a.commandPalette
	if p == nil || !a.canOpenPalette() || item.run == nil {
		return
	}
	if item.pane != nil && (item.pane.closing || a.findSessionTabByID(item.pane.id) != item.pane) {
		return
	}
	if p.source != a.activeSessionTab() && item.pane == nil {
		a.closeCommandPalette()
		return
	}
	a.commandPalette = nil
	a.touchActivity()
	item.run()
	if d := a.aiTerminal; d != nil && d.pane == p.source {
		d.fromHostSearch, d.fromFiles = p.fromHostSearch, p.fromFiles
	}
	if d := a.aiChat; d != nil && d.pane == p.source && (item.id == "action:ai_chat" || item.id == "action:agent" || strings.HasPrefix(item.id, "action:diagnose_")) {
		d.fromHostSearch, d.fromFiles = p.fromHostSearch, p.fromFiles
	}
	if active := a.activeSessionTab(); active != nil && a.terminalShouldAutoFocus(active) {
		a.terminalFocus = active.term
	}
}

// Preserve the selected target across live list changes. A missing target
// requires an explicit selection, even if another item moved into its row.
func (p *commandPaletteState) selection(items []paletteItem, changed bool) int {
	if len(items) == 0 {
		return -1
	}
	if changed || p.selectedID == "" {
		p.selectedID = items[0].id
		return 0
	}
	for i, item := range items {
		if item.id == p.selectedID {
			return i
		}
	}
	return -1
}

func (a *App) renderCommandPalette(c *ui.Context) {
	p := a.commandPalette
	if p == nil {
		return
	}
	if !a.canOpenPalette() {
		a.commandPalette = nil
		return
	}
	palette := colors(c)
	dialog := ui.DialogBase(c, &p.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 560)
		panel.Padding(12).Gap(8)
		// SearchField consumes Escape to clear the query. The palette closes
		// in one step, so let the dialog handle Escape for a regular input.
		hint := a.tr("搜索主机、会话或操作…", "Search hosts, sessions, or actions...")
		input := ui.TextInput(c.Key("command-palette-input"), &p.query).
			Label(hint).Placeholder(hint).FillWidth().Height(36).
			Background(palette.InputBg).Border(1, palette.BorderStrong).Radius(6)
		if p.focusInput {
			input.Focus()
			p.focusInput = false
		}
		filtered := filterPaletteItems(a.collectPaletteItems(), p.query)
		target := strings.TrimSpace(p.query)
		if _, _, _, err := parseQuickJumpTarget(target); err == nil {
			// Keep matches for saved routes ahead of a new, unsaved connection.
			filtered = append(filtered, paletteItem{
				id:    "quick:" + target,
				title: a.trf("快速连接 %s", "Quick Connect %s", target),
				run:   func() { a.openQuickConnection(0, target) },
			})
		}
		selected := p.selection(filtered, input.Changed())
		previous := selected
		if len(filtered) > 0 {
			switch {
			case input.Shortcut(0, ui.KeyDown):
				selected = min(selected+1, len(filtered)-1)
			case input.Shortcut(0, ui.KeyUp):
				selected = max(0, selected-1)
			}
			if selected != previous {
				p.selectedID = filtered[selected].id
			}
		}
		if input.Submitted() && selected >= 0 {
			a.executePaletteItem(filtered[selected])
			return
		}

		ui.Scroll(c.Key("command-palette-list")).MaxHeight(340).Gap(2).Children(func() {
			if len(filtered) == 0 {
				ui.Box(c).Padding(24, 0).Center().Children(func() {
					ui.Text(c, a.tr("未找到匹配项", "No matching commands or hosts")).FontSize(13).TextColor(palette.TextMuted)
				})
				return
			}
			for i, item := range filtered {
				row := ui.ButtonBase(c.Key("cp-"+item.id)).Label(item.category+" "+item.title).AccessSelected(i == selected).
					FillWidth().Height(34).Padding(0, 10).Radius(6).Cursor(ui.CursorPointer).
					Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(10)
				if i == selected {
					row.Background(palette.Selection)
					if selected != previous || input.Changed() {
						row.ScrollIntoView()
					}
				} else if row.Hovered() {
					row.Background(palette.CardBgHover)
				}
				if item.subtitle != "" {
					row.Tooltip(item.subtitle)
				}
				row.Children(func() {
					ui.Text(c, item.title).FontSize(13).TextColor(palette.TextPrimary).SingleLine().TruncateMiddle().Shrink(1)
					if item.shortcut != "" {
						ui.Text(c, item.shortcut).FontSize(12).TextColor(palette.TextMuted).SingleLine()
					} else if item.pane != nil || item.hostID != 0 {
						ui.Text(c, item.category).FontSize(12).TextColor(palette.TextSecondary).SingleLine()
					}
				})
				if row.Clicked() {
					a.executePaletteItem(item)
					return
				}
			}
		})
	})
	if dialog.Dismissed() {
		a.closeCommandPalette()
	}
}
