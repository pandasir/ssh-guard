package desktopui

import (
	"bytes"
	"context"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type commandHistoryView struct {
	pane       *SessionTab
	entries    []store.HistoryEntry
	dialog     *historyDialog
	suggestion *completion
}

type completion struct {
	live       *sshproxy.LiveSession
	generation uint64
	prefix     string
	command    []byte
}

type historyDialog struct {
	open, confirmClear bool
	query              string
	err                string
}

func supportsHistory(pane *SessionTab) bool {
	return pane != nil && pane.kind == tabKindSSH && pane.host.ID > 0 && !pane.ephemeral && !pane.closing && pane.host.RouteMode != store.RoutePTYJump
}

func (h *commandHistoryView) clear() {
	store.ClearHistoryBuffers(h.entries)
	*h = commandHistoryView{}
}

func (a *App) clearPaneHistory(pane *SessionTab) {
	if a.history.pane == pane {
		a.history.clear()
	}
}

func (a *App) applyHistoryPreference() {
	for _, pane := range a.tabs {
		if pane.conn != nil {
			if live := pane.conn.liveSession(); live != nil {
				live.SetHistoryEnabled(!a.termPrefs.DisableHistory)
			}
		}
	}
	a.history.clear()
	a.refreshHistory(a.activeSessionTab())
}

func (a *App) refreshHistory(pane *SessionTab) {
	if !a.unlocked || !supportsHistory(pane) || a.activeSessionTab() != pane || a.store == nil {
		return
	}
	h := &a.history
	if h.pane != pane {
		h.clear()
	}
	if h.dialog == nil && (a.termPrefs.DisableHistory || pane.status != "connected") {
		return
	}
	h.pane = pane
	store.ClearHistoryBuffers(h.entries)
	h.suggestion = nil
	entries, err := a.store.CommandHistory(context.Background(), a.vault, pane.host)
	h.entries = entries
	if err != nil && h.dialog != nil {
		h.dialog.err = err.Error()
	}
}

func (a *App) openHistory() {
	pane := a.activeSessionTab()
	if !a.unlocked || !supportsHistory(pane) || a.hasOtherBlockingModal(pane) {
		return
	}
	a.touchActivity()
	a.closeSiblingModals()
	a.history.pane = pane
	a.history.dialog = &historyDialog{open: true}
	a.refreshHistory(pane)
}

func (a *App) closeHistoryDialog() {
	a.history.dialog = nil
	if a.termPrefs.DisableHistory {
		a.history.clear()
	}
	if active := a.activeSessionTab(); active != nil {
		a.terminalFocus = active.term
	}
}

func (a *App) historyPrompt(pane *SessionTab) (string, uint64, *sshproxy.LiveSession) {
	if !a.unlocked || pane == nil || pane != a.history.pane || pane != a.activeSessionTab() || a.isSyncInputActive() ||
		pane.status != "connected" || pane.conn == nil || pane.term == nil || a.hasSecurityPromptOpen(pane) || a.termPrefs.DisableHistory {
		return "", 0, nil
	}
	live := pane.conn.liveSession()
	if live == nil {
		return "", 0, nil
	}
	prefix, generation, ok := live.CommandPrefix()
	if !ok {
		return "", 0, nil
	}
	return prefix, generation, live
}

func (a *App) acceptCompletion(id int) bool {
	pane, suggestion := a.activeSessionTab(), a.history.suggestion
	if suggestion == nil || pane == nil || id != pane.id || !a.terminalShouldAutoFocus(pane) {
		return false
	}
	prefix, generation, live := a.historyPrompt(pane)
	if live != suggestion.live || generation != suggestion.generation || prefix != suggestion.prefix {
		return false
	}
	// Use the terminal's ordered input queue. Accepting never sends Enter.
	pane.term.Send(suggestion.command[len(prefix):])
	a.history.suggestion = nil
	a.terminalFocus = pane.term
	return true
}

func (a *App) renderCompletion(c *ui.Context, pane *SessionTab) {
	h := &a.history
	h.suggestion = nil
	if !a.terminalShouldAutoFocus(pane) {
		return
	}
	prefix, generation, live := a.historyPrompt(pane)
	if live == nil || utf8.RuneCountInString(prefix) < 2 || strings.HasPrefix(prefix, " ") {
		return
	}
	command := h.suggest(prefix, pane, live)
	if command == nil {
		return
	}
	h.suggestion = &completion{live: live, generation: generation, prefix: prefix, command: command}
	label := string(command)
	palette := colors(c)
	button := ui.ButtonBase(c.Key("history-completion")).Absolute().ZIndex(1).Top(8).Right(10).
		MaxWidth(280).Padding(5, 9).Radius(6).Border(1, palette.Border).Background(palette.ModalBg).Cursor(ui.CursorPointer).
		Label(a.tr("补全命令", "Complete Command")).Tooltip(label + "  (→)").KeepFocus()
	button.Children(func() {
		ui.Text(c, label).Font("monospace").FontSize(12).TextColor(palette.TextSecondary).SingleLine().TruncateMiddle().Shrink(1)
	})
	if button.Clicked() {
		a.acceptCompletion(pane.id)
	}
}

// Commands from this host take precedence over common read-only subcommands.
// Path suggestions use only the already loaded, visible SFTP listing.
func (h *commandHistoryView) suggest(prefix string, pane *SessionTab, live *sshproxy.LiveSession) []byte {
	for _, entry := range h.entries {
		if len(entry.Command) > len(prefix) && bytes.HasPrefix(entry.Command, []byte(prefix)) {
			return entry.Command
		}
	}
	for _, cmd := range [...]string{
		"docker ps", "docker compose ps", "docker compose logs", "docker logs --tail ", "docker images", "docker stats",
		"git status", "git log --oneline", "git diff", "git branch", "systemctl status ", "systemctl list-units",
		"journalctl -u ", "journalctl --since ", "df -h", "du -sh ", "free -h", "ls -la", "tail -f ", "uname -a", "uptime",
	} {
		if len(cmd) > len(prefix) && strings.HasPrefix(cmd, prefix) {
			return []byte(cmd)
		}
	}
	p := pane.remoteFiles
	if p == nil || p.live != live || p.list.Path == "" {
		return nil
	}
	command, arg, ok := strings.Cut(prefix, " ")
	if !ok || arg == "" {
		return nil
	}
	switch command {
	case "cd", "ls", "cat", "less", "tail", "head":
	default:
		return nil
	}
	dir, base := path.Split(arg)
	lookup := path.Clean(dir)
	if !path.IsAbs(dir) {
		cwd := live.WorkingDirectory().Path
		if cwd == "" {
			return nil
		}
		lookup = path.Join(cwd, dir)
	}
	if lookup != p.list.Path {
		return nil
	}
	for _, entry := range p.visibleEntries() {
		name := entry.Name()
		if !strings.HasPrefix(name, base) || command == "cd" && !entry.IsDir() || strings.HasPrefix(name, "-") {
			continue
		}
		// Remote names must never introduce shell metacharacters into input.
		if strings.IndexFunc(name, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("-._", r)
		}) >= 0 {
			continue
		}
		if entry.IsDir() {
			name += "/"
		}
		if name != base {
			return []byte(prefix + name[len(base):])
		}
	}
	return nil
}

func (a *App) deleteHistory(d *historyDialog, id int64) {
	if a.history.dialog != d || !a.unlocked || a.history.pane != a.activeSessionTab() {
		return
	}
	if err := a.store.DeleteCommandHistory(context.Background(), a.vault, a.history.pane.host, id); err != nil {
		d.err = err.Error()
		return
	}
	d.confirmClear = false
	a.refreshHistory(a.history.pane)
}

func (a *App) renderHistoryDialog(c *ui.Context) {
	d, pane := a.history.dialog, a.history.pane
	if d == nil {
		return
	}
	if pane == nil || pane != a.activeSessionTab() || !a.unlocked {
		a.history.clear()
		return
	}
	dialog := ui.DialogBase(c.Key(d), &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 640)
		a.modalHeader(c, a.trf("命令历史 · %s", "Command History · %s", pane.host.Name), a.closeHistoryDialog)
		errorBanner(c, d.err)
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.TextInput(c.Key("filter-history"), &d.query).AutoFocus().Grow(1).Placeholder(a.tr("搜索命令…", "Search commands..."))
			if d.confirmClear {
				if subtleButton(c, a.tr("取消", "Cancel"), 4, 10).Clicked() {
					d.confirmClear = false
				}
				if dangerActionButton(c, a.tr("确认清空该主机历史", "Clear Host History"), 4, 10).Clicked() {
					a.deleteHistory(d, 0)
				}
			} else if len(a.history.entries) > 0 && subtleButton(c, a.tr("清空", "Clear"), 4, 10).Clicked() {
				d.confirmClear = true
			}
		})
		query := strings.ToLower(strings.TrimSpace(d.query))
		prefix, _, live := a.historyPrompt(pane)
		ui.Scroll(c.Key("history-list")).MaxHeight(360).Gap(3).Children(func() {
			count := 0
			originalCount := len(a.history.entries)
			for _, entry := range a.history.entries {
				line := string(entry.Command)
				if !strings.Contains(strings.ToLower(line), query) {
					continue
				}
				count++
				ui.Row(c.Key(entry.ID)).Gap(6).Height(36).AlignItems(ui.Center).Children(func() {
					ui.Text(c, entry.When.Format("01-02 15:04")).FontSize(11).TextColor(colors(c).TextMuted).SingleLine()
					ui.Text(c, line).Font("monospace").FontSize(12).Grow(1).SingleLine().TruncateMiddle().Tooltip(line)
					if iconToolButton(c, iconCopySVG, a.tr("复制命令", "Copy Command"), false).Clicked() {
						c.Services().WriteClipboard(line)
					}
					if applyDisabledButton(subtleButton(c, a.tr("填入", "Insert"), 4, 8), live == nil || prefix != "").Clicked() {
						if current, _, now := a.historyPrompt(pane); now != nil && now == live && current == "" {
							pane.term.Send(entry.Command)
							a.closeHistoryDialog()
						}
					}
					if iconToolButton(c, iconCloseSVG, a.tr("移除记录", "Remove Entry"), false).Clicked() {
						a.deleteHistory(d, entry.ID)
					}
				})
				if d != a.history.dialog || len(a.history.entries) != originalCount {
					return
				}
			}
			if count == 0 {
				ui.Text(c, a.tr("暂无匹配命令", "No matching commands")).FontSize(12).TextColor(colors(c).TextMuted).Padding(10)
			}
		})
	})
	if dialog.Dismissed() {
		a.closeHistoryDialog()
	}
}
