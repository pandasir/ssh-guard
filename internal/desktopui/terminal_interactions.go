package desktopui

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

type pastePreviewDialog struct {
	open       bool
	tabID      int
	localGen   uint64
	text       string
	lineCount  int
	broadcast  bool
	recipients []syncRecipient
	preview    string
	draft      *paneSnippetOperation
}

// Keep local edits ordered with ordinary typing. A queued event belongs only
// to the draft that accepted it, even if the user changes panes before delivery.
func (a *App) queueDraftInput(tab *SessionTab, text string, enter bool) bool {
	if tab == nil || tab.snippet == nil || !tab.snippet.ai || tab.term == nil {
		return false
	}
	op := tab.snippet
	action := op.live.CommandDraftAction(text, enter)
	if action == nil {
		return !chanReady(op.done)
	}
	if tab != a.activeSessionTab() || tab.closing || tab.conn.liveSession() != op.live || a.isSyncInputActive() || a.hasSecurityPromptOpen(tab) {
		return true
	}
	a.touchActivity()
	if queue, ok := any(tab.term).(interface{ QueueInputAction(func()) }); ok {
		queue.QueueInputAction(action)
	}
	return true
}

func summarizeMultilinePaste(text string) (lineCount int, preview string) {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")
	// Do not count a single trailing newline as an extra blank line in the headline count
	// unless the entire text is just newlines.
	lineCount = len(lines)
	if lineCount > 1 && lines[len(lines)-1] == "" {
		lineCount--
		lines = lines[:len(lines)-1]
	}
	if lineCount < 1 {
		lineCount = 1
	}
	limit := min(len(lines), 3)
	out := make([]string, 0, limit+1)
	for i := 0; i < limit; i++ {
		line := lines[i]
		runes := []rune(line)
		if len(runes) > 120 {
			line = string(runes[:119]) + "…"
		}
		out = append(out, line)
	}
	if len(lines) > 3 {
		out = append(out, fmt.Sprintf("… 其余 %d 行", len(lines)-3))
	}
	return lineCount, strings.Join(out, "\n")
}

func (a *App) findSessionTabByID(tabID int) *SessionTab {
	for _, tab := range a.tabs {
		if tab != nil && tab.id == tabID {
			return tab
		}
	}
	return nil
}

func (a *App) handleTerminalPaste(tabID int, localGen uint64, d transfer.Data) bool {
	if !a.unlocked {
		return false
	}
	raw, err := d.Read(transfer.Text)
	if err != nil || len(raw) == 0 {
		return false
	}
	text := string(raw)
	tab := a.findSessionTabByID(tabID)
	if tab == nil || tab.closing || tab.localGen != localGen || tab.term == nil {
		return false
	}
	if !strings.ContainsAny(text, "\r\n") {
		return a.queueDraftInput(tab, text, false)
	}
	var draft *paneSnippetOperation
	if tab.snippet != nil && tab.snippet.ai && (tab.snippet.live.HasCommandDraft() || !chanReady(tab.snippet.done)) {
		draft = tab.snippet
		text = strings.TrimRight(text, "\r\n")
		if text == "" || strings.ContainsAny(text, "\r\n") {
			a.pushToast(a.tr("命令草稿仅支持单行文本", "Command drafts accept one line only"), "", "warning")
			return true
		}
	}
	lineCount, preview := summarizeMultilinePaste(text)
	a.touchActivity()
	a.pastePreview = &pastePreviewDialog{
		open:       true,
		tabID:      tabID,
		localGen:   localGen,
		text:       text,
		lineCount:  lineCount,
		broadcast:  tab.workspace != nil && tab.workspace.syncInput.Load(),
		recipients: a.syncRecipients(tab),
		preview:    preview,
		draft:      draft,
	}
	return true
}

func (a *App) clearPastePreview() {
	if a.pastePreview != nil {
		a.pastePreview.text = ""
		a.pastePreview.preview = ""
		a.pastePreview.recipients = nil
		a.pastePreview = nil
	}
}

func (a *App) clearPastePreviewForTab(tabID int) {
	if a.pastePreview != nil && a.pastePreview.tabID == tabID {
		a.clearPastePreview()
	}
}

func (a *App) confirmPastePreview() {
	d := a.pastePreview
	if d == nil {
		return
	}
	text := d.text
	tabID := d.tabID
	localGen := d.localGen
	recipients := d.recipients
	a.clearPastePreview()

	if !a.unlocked || text == "" {
		return
	}
	tab := a.findSessionTabByID(tabID)
	if tab == nil || tab.closing || tab.localGen != localGen || tab.term == nil || tab != a.activeSessionTab() {
		return
	}
	if d.broadcast != a.isSyncInputActive() || !slices.Equal(recipients, a.syncRecipients(tab)) || (d.broadcast && len(recipients) == 0) {
		a.pushToast(a.tr("同步目标已变化，请重新粘贴", "Sync targets changed. Paste again."), "", "warning")
		a.terminalFocus = tab.term
		return
	}
	a.touchActivity()
	if d.draft != nil {
		if tab.snippet == d.draft {
			a.queueDraftInput(tab, text, false)
		}
	} else if !a.queueDraftInput(tab, text, false) {
		tab.term.Paste(text)
	}
	a.terminalFocus = tab.term
}

func (a *App) cancelPastePreview() {
	d := a.pastePreview
	if d == nil {
		return
	}
	tabID := d.tabID
	a.clearPastePreview()
	if active := a.activeSessionTab(); active != nil && active.id == tabID && active.term != nil {
		a.terminalFocus = active.term
	}
}

func (a *App) renderPastePreviewModal(c *ui.Context) {
	d := a.pastePreview
	if d == nil {
		return
	}
	tab := a.findSessionTabByID(d.tabID)
	if tab == nil || tab.closing || tab != a.activeSessionTab() {
		a.clearPastePreview()
		return
	}
	palette := colors(c)
	dialog := ui.DialogBase(c, &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 520)
		title := a.trf("确认粘贴多行文本（共 %d 行）", "Confirm multi-line paste (%d lines)", d.lineCount)
		if d.broadcast {
			title = a.trf(
				"确认粘贴多行文本（共 %d 行 · 同步至 %d 个窗格）",
				"Confirm multi-line paste (%d lines · broadcast to %d panes)",
				d.lineCount, len(d.recipients),
			)
		}
		a.modalHeader(c, title, a.cancelPastePreview)
		for _, target := range d.recipients {
			ui.Text(c, a.paneLabel(target.pane)).FontSize(12).TextColor(palette.Warn).SingleLine().TruncateMiddle()
		}

		ui.Box(c).FillWidth().Padding(10, 12).Radius(6).
			Background(palette.InputBg).Border(1, palette.BorderStrong).
			Children(func() {
				ui.Text(c, d.preview).Font("monospace").FontSize(12).TextColor(palette.TextSecondary)
			})

		ui.Row(c).Justify(ui.End).Gap(8).Margin(4, 0, 0, 0).Children(func() {
			if subtleButton(c, a.tr("取消", "Cancel"), 6, 12).Clicked() {
				a.cancelPastePreview()
			}
			if glowPrimaryButton(c, a.tr("确认粘贴", "Paste"), 6, 15).Clicked() {
				a.confirmPastePreview()
			}
		})
	})
	if dialog.Dismissed() {
		a.cancelPastePreview()
	}
}

type openURLDialog struct {
	open  bool
	tabID int
	url   string
}

func parseSafeExternalURL(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.IndexFunc(trimmed, unicode.IsControl) >= 0 {
		return "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return "", false
	}
	return u.String(), true
}

func (a *App) handleTerminalOpenLink(tabID int, link string) bool {
	if !a.unlocked {
		return false
	}
	trimmed := strings.TrimSpace(link)
	if trimmed == "" {
		return false
	}
	if safeURL, ok := parseSafeExternalURL(trimmed); ok {
		a.touchActivity()
		a.openURLModal = &openURLDialog{
			open:  true,
			tabID: tabID,
			url:   safeURL,
		}
		return true
	}
	// Block other URI schemes (e.g. file://, javascript:) from auto-opening externally.
	lower := strings.ToLower(trimmed)
	if strings.Contains(trimmed, "://") || strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "mailto:") {
		return true
	}
	return a.openRemotePathFromTerminal(tabID, trimmed)
}

func (a *App) confirmOpenURLModal() {
	d := a.openURLModal
	if d == nil {
		return
	}
	target := d.url
	tabID := d.tabID
	a.openURLModal = nil
	if !a.unlocked || target == "" {
		return
	}
	a.touchActivity()
	if a.openURLFn != nil {
		if err := a.openURLFn(target); err != nil {
			a.pushToast(a.tr("打开链接失败", "Failed to open link"), err.Error(), "error")
		}
	}
	if active := a.activeSessionTab(); active != nil && active.id == tabID && active.term != nil {
		a.terminalFocus = active.term
	}
}

func (a *App) cancelOpenURLModal() {
	d := a.openURLModal
	if d == nil {
		return
	}
	tabID := d.tabID
	a.openURLModal = nil
	if active := a.activeSessionTab(); active != nil && active.id == tabID && active.term != nil {
		a.terminalFocus = active.term
	}
}

func (a *App) renderOpenURLModal(c *ui.Context) {
	d := a.openURLModal
	if d == nil {
		return
	}
	palette := colors(c)
	dialog := ui.DialogBase(c, &d.open, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 480)
		a.modalHeader(c, a.tr("打开外部链接？", "Open External Link?"), a.cancelOpenURLModal)

		ui.Box(c).FillWidth().Padding(8, 10).Radius(6).
			Background(palette.InputBg).Border(1, palette.BorderStrong).
			Children(func() {
				ui.Text(c, d.url).Font("monospace").FontSize(12).TextColor(palette.TextSecondary)
			})

		ui.Row(c).Justify(ui.End).Gap(8).Margin(4, 0, 0, 0).Children(func() {
			if subtleButton(c, a.tr("取消", "Cancel"), 6, 12).Clicked() {
				a.cancelOpenURLModal()
			}
			if glowPrimaryButton(c, a.tr("在浏览器中打开", "Open in Browser"), 6, 15).Clicked() {
				a.confirmOpenURLModal()
			}
		})
	})
	if dialog.Dismissed() {
		a.cancelOpenURLModal()
	}
}
