package desktopui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

// The view owns the snapshots until this turn ends. Only attach explicit
// choices, never the input stream or the whole terminal buffer.
type aiAttachment struct {
	comparison  *fleetSources
	label, text string
	historyID   int64
	commandID   uint64
}

type aiAttachments struct {
	items         []aiAttachment
	lines, err    string
	choosingLines bool
}

func (at *aiAttachments) prompt(question string) string {
	var b strings.Builder
	b.WriteString(question)
	for _, item := range at.items {
		fmt.Fprintf(&b, "\n\n[%s]\n%s", item.label, item.text)
	}
	return b.String()
}

// Provided by the repository MyGo patch. The reader enforces the first row
// belonging to the current connection, even when a terminal is reused.
type aiOutputReader interface {
	ai.TerminalOutput
	OutputReady() bool
	RecentLines(lines, maxBytes int) (string, error)
}

type commandGrid interface {
	CommandOutputContext(id uint64, maxBytes int, beforeLine func(string)) (prefix, text, suffix string, err error)
}

type commandOutput struct {
	grid commandGrid
	id   uint64
}

// Run the existing credential boundary checks against the chosen command's
// grid rows, never an approximation made from the last N lines.
func (s commandOutput) OutputContext(_ int, maxBytes int, beforeLine func(string)) (string, string, string, error) {
	return s.grid.CommandOutputContext(s.id, maxBytes, beforeLine)
}

func (a *App) canAttachTerminal(pane *SessionTab) bool {
	if !a.canUseTerminalAI(pane) || pane.host.RouteMode == store.RoutePTYJump {
		return false
	}
	reader, ok := any(pane.term).(aiOutputReader)
	return ok && reader.OutputReady()
}

func (a *App) validAIAttachments(pane *SessionTab, at *aiAttachments) bool {
	if len(at.items) == 0 {
		return true
	}
	if !a.canAttachTerminal(pane) && slices.ContainsFunc(at.items, func(item aiAttachment) bool { return item.comparison == nil }) {
		return false
	}
	var ids []int64
	for _, item := range at.items {
		if item.historyID != 0 {
			ids = append(ids, item.historyID)
		}
	}
	if len(ids) == 0 {
		return true
	}
	if a.termPrefs.DisableHistory || !supportsHistory(pane) {
		return false
	}
	entries, err := a.store.CommandHistoryByIDs(context.Background(), a.vault, pane.host, ids)
	if err != nil {
		return false
	}
	defer store.ClearHistoryBuffers(entries)
	for _, item := range at.items {
		if item.historyID == 0 {
			continue
		}
		line := item.text
		if item.commandID != 0 {
			live := pane.conn.liveSession()
			if live == nil || !slices.ContainsFunc(live.RecentCommands(), func(record sshproxy.CommandRecord) bool {
				return record.ID == item.commandID && record.HistoryID == item.historyID
			}) {
				return false
			}
			line, _, _ = strings.Cut(line, "\n")
		}
		if !slices.ContainsFunc(entries, func(entry store.HistoryEntry) bool {
			return entry.ID == item.historyID && string(entry.Command) == line
		}) {
			return false
		}
	}
	return true
}

func (a *App) addAIAttachment(pane *SessionTab, at *aiAttachments, item aiAttachment) {
	if !a.canAttachTerminal(pane) || strings.TrimSpace(item.text) == "" {
		at.err = a.tr("该来源不可用。", "Source unavailable.")
		return
	}
	_, sources, reason := a.aiAccess(pane)
	if reason != "" {
		at.err = reason
		return
	}
	next := slices.Clone(at.items)
	index := slices.IndexFunc(next, func(old aiAttachment) bool { return old.label == item.label && old.historyID == item.historyID })
	if index < 0 {
		next = append(next, item)
	} else {
		next[index] = item
	}
	// Reject ambiguous credentials in each source separately, before combining
	// it with other sources for consistent host aliases in the final preview.
	if _, err := a.aiRedact(item.text, sources); err != nil {
		at.err = a.aiRequestError(err)
		return
	}
	proposed := aiAttachments{items: next}
	if _, err := a.aiRedact(proposed.prompt(""), sources); err != nil {
		at.err = a.aiRequestError(err)
		return
	}
	a.touchActivity()
	*at = proposed
}

func (a *App) readAIOutput(pane *SessionTab, lines int) (string, string) {
	if !a.canAttachTerminal(pane) {
		return "", a.tr("终端输出不可用。", "Terminal output unavailable.")
	}
	text, err := ai.ReadTerminalOutput(any(pane.term).(aiOutputReader), lines)
	if err == ai.ErrSensitive {
		return "", a.aiRequestError(err)
	}
	if err != nil {
		return "", a.tr("请减少行数，或手动选取本次连接的输出。", "Select fewer lines or select output from this connection.")
	}
	return text, ""
}

func (a *App) addRecentOutput(pane *SessionTab, at *aiAttachments) {
	n, err := strconv.Atoi(strings.TrimSpace(at.lines))
	if err != nil || n < 1 || n > ai.MaxTextBytes {
		at.err = a.tr("请输入有效的行数。", "Enter a valid line count.")
		return
	}
	text, reason := a.readAIOutput(pane, n)
	if reason != "" {
		at.err = reason
		return
	}
	a.addAIAttachment(pane, at, aiAttachment{label: a.tr("最近输出", "Recent output"), text: text})
}

func (a *App) commandResult(event sshproxy.CommandCompletion) string {
	code := a.tr("未知", "unknown")
	if event.HasCode {
		code = strconv.Itoa(event.ExitCode)
	}
	return a.trf("耗时 %s，退出码 %s", "Duration %s, exit code %s", event.Duration.Round(time.Millisecond), code)
}

func (a *App) commandEvidence(grid commandGrid, record sshproxy.CommandRecord, line string) (aiAttachment, error) {
	text, err := ai.ReadTerminalOutput(commandOutput{grid, record.ID}, 0)
	if err != nil || strings.TrimSpace(text) == "" {
		return aiAttachment{}, err
	}
	return aiAttachment{
		label:     a.tr("命令输出", "Command Output") + " · " + record.CompletedAt.Format("15:04:05"),
		historyID: record.HistoryID, commandID: record.ID,
		text: line + "\n" + a.commandResult(record.CommandCompletion) + "\n" + text,
	}, nil
}

func (a *App) commandOutputMenu(m *ui.Menu, pane *SessionTab, at *aiAttachments, live *sshproxy.LiveSession) {
	grid, ok := any(pane.term).(commandGrid)
	if !ok {
		return
	}
	commands := live.RecentCommands()
	var available []sshproxy.CommandRecord
	labels := make(map[int64]string)
	for _, entry := range a.history.entries {
		for _, record := range commands {
			if record.HistoryID == entry.ID {
				available = append(available, record)
				labels[entry.ID] = string(entry.Command)
			}
		}
	}
	if len(available) == 0 {
		return
	}
	title := a.tr("命令输出", "Command Output")
	m.Submenu(title, func(sub *ui.Menu) {
		for _, record := range available {
			line := labels[record.HistoryID]
			when := record.CompletedAt.Format("15:04:05")
			label := fmt.Sprintf("%s  %.64s", when, line)
			if record.HasCode && record.ExitCode != 0 {
				label += a.trf(" · 退出码 %d", " · exit %d", record.ExitCode)
			}
			if !sub.Item(label).ID(fmt.Sprintf("output-%d", record.ID)).Chosen() {
				continue
			}
			item, err := a.commandEvidence(grid, record, line)
			if err == ai.ErrSensitive {
				at.err = a.aiRequestError(err)
				return
			}
			if err != nil || item.text == "" || pane.conn.liveSession() != live {
				at.err = a.tr("无法确认命令输出，请选取文本或指定最近行数。", "Command output unavailable. Select text or specify recent lines.")
				return
			}
			a.addAIAttachment(pane, at, item)
		}
	})
}

func (a *App) aiAttachmentMenu(m *ui.Menu, pane *SessionTab, at *aiAttachments) {
	if !a.canAttachTerminal(pane) {
		return
	}
	title := a.tr("终端选区", "Terminal Selection")
	selected := terminalSelection(pane.term)
	if m.Item(title).ID("attach-" + selectionID(pane, selected)).Disabled(selected == "").Chosen() {
		text, reason := a.readAIOutput(pane, 0)
		if reason != "" {
			at.err = reason
		} else if text == selected {
			a.addAIAttachment(pane, at, aiAttachment{label: title, text: text})
		}
	}
	if m.Item(a.tr("最近输出…", "Recent Output…")).Chosen() {
		at.lines, at.err, at.choosingLines = "20", "", true
	}
	if pane.kind != tabKindSSH {
		return
	}
	live := pane.conn.liveSession()
	if live == nil {
		return
	}
	cwd := live.WorkingDirectory().Path
	title = a.tr("工作目录", "Working Directory")
	if m.Item(title).Disabled(cwd == "").Chosen() {
		a.addAIAttachment(pane, at, aiAttachment{label: title, text: cwd})
	}
	event, ok := live.LastCommandCompletion()
	title = a.tr("命令结果", "Command Result")
	if m.Item(title).Disabled(!ok).Chosen() && ok {
		a.addAIAttachment(pane, at, aiAttachment{label: title, text: a.commandResult(event)})
	}
	title = a.tr("命令历史", "Command History")
	if a.termPrefs.DisableHistory || !supportsHistory(pane) || a.history.pane != pane || len(a.history.entries) == 0 {
		m.Item(title).Disabled(true)
		return
	}
	a.commandOutputMenu(m, pane, at, live)
	m.Submenu(title, func(sub *ui.Menu) {
		for _, entry := range a.history.entries {
			if !store.HistoryEligible(entry.Command) {
				continue
			}
			line := string(entry.Command)
			if sub.Item(entry.When.Format("01-02 15:04") + "  " + fmt.Sprintf("%.64s", line)).ID(fmt.Sprintf("entry-%d", entry.ID)).Chosen() {
				a.addAIAttachment(pane, at, aiAttachment{label: title, text: line, historyID: entry.ID})
			}
		}
	})
}

func (a *App) renderAIAttachments(c *ui.Context, pane *SessionTab, at *aiAttachments) {
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		applyDisabledButton(subtleButton(c, a.tr("添加上下文", "Add Context"), 4, 8), !a.canAttachTerminal(pane)).
			Menu(func(m *ui.Menu) { a.aiAttachmentMenu(m, pane, at) })
		if at.choosingLines {
			submitted := ui.TextInput(c.Key("recent-count"), &at.lines).Width(66).Label(a.tr("最近行数", "Line count")).Submitted()
			if subtleButton(c, a.tr("加入", "Add"), 4, 8).Clicked() || submitted {
				a.addRecentOutput(pane, at)
			}
			if iconToolButton(c, iconCloseSVG, a.tr("取消添加", "Cancel attachment"), false).Clicked() {
				at.lines, at.err, at.choosingLines = "", "", false
			}
		}
	})
	if len(at.items) > 0 {
		ui.Scroll(c.Key("attachments")).MaxHeight(82).Gap(2).Children(func() {
			for i, item := range at.items {
				remove := false
				ui.Row(c.Key(i)).AlignItems(ui.Center).Gap(6).Children(func() {
					label := item.label
					if item.historyID != 0 && item.commandID == 0 {
						label += " · " + item.text
					}
					ui.Text(c, label).FontSize(12).SingleLine().TruncateMiddle().Grow(1).Shrink(1)
					remove = iconToolButton(c, iconCloseSVG, a.tr("移除", "Remove ")+item.label, false).Clicked()
				})
				if remove {
					at.items = slices.Delete(at.items, i, i+1)
					at.err = ""
					break
				}
			}
		})
	}
	errorBanner(c, at.err)
}
