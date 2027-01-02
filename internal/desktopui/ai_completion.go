package desktopui

import (
	"strings"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

type aiCompletion struct {
	revision     uint64
	primary      bool
	fromTerminal bool
	prefix       string
	draft        string
	accepted     bool
}

func (a *App) completeCommand() {
	a.openTerminalAI(ai.Complete, "")
}

func (a *App) canCompleteCommand(pane *SessionTab) bool {
	_, _, ok := a.completionTarget(pane)
	return ok
}

func (a *App) completionTarget(pane *SessionTab) (revision uint64, primary, available bool) {
	if !a.canUseTerminalAI(pane) || pane.workspace != nil && pane.workspace.syncInput.Load() {
		return 0, false, false
	}
	if screen, ok := any(pane.term).(interface{ AltScreen() bool }); ok && screen.AltScreen() {
		return 0, false, false
	}
	if pane.kind == tabKindLocal {
		return 0, false, true
	}
	live := pane.conn.liveSession()
	if live == nil {
		return 0, false, false
	}
	return live.CompletionContext()
}

func (a *App) initAICompletion(d *terminalAI) bool {
	revision, primary, ok := a.completionTarget(d.pane)
	if !ok {
		return false
	}
	d.completion = &aiCompletion{revision: revision, primary: primary}
	return true
}

func (a *App) validAICompletion(d *terminalAI) bool {
	if d.task != ai.Complete {
		return true
	}
	c := d.completion
	revision, primary, ok := a.completionTarget(d.pane)
	if c == nil || !ok || revision != c.revision || primary != c.primary {
		return false
	}
	if c.fromTerminal {
		prefix, _, live := a.historyPrompt(d.pane)
		return live == d.live && c.prefix == prefix
	}
	return true
}

// Completion can legitimately start with an unfinished quote or pipeline.
// Require a lossless prefix here and validate the complete command on receipt.
func (a *App) validCompletionPrefix(d *terminalAI, prefix string) bool {
	if store.ValidateSnippetCommand([]byte(prefix)) != nil || strings.ContainsAny(prefix, "⟦⟧\ufffd") {
		return false
	}
	redacted, err := a.aiRedact(prefix, d.sources)
	return err == nil && redacted == prefix
}

func (a *App) completionPrefix(d *terminalAI) string {
	if !d.completion.primary || !a.validAICompletion(d) {
		return ""
	}
	prefix, _, live := a.historyPrompt(d.pane)
	if live != d.live || !store.HistoryEligible([]byte(prefix)) || !a.validCompletionPrefix(d, prefix) {
		return ""
	}
	return prefix
}

func (a *App) prepareAICompletion(d *terminalAI) bool {
	if !a.validAICompletion(d) {
		return false
	}
	if d.preview {
		first, _, _ := strings.Cut(d.text, "\n")
		if first != d.completion.prefix {
			d.err = a.tr("请保留首行的命令前缀。", "Keep the original command prefix on the first line.")
			return false
		}
		return true
	}
	if !a.validCompletionPrefix(d, d.text) {
		d.err = a.tr("请输入不含敏感信息的单行前缀。", "Enter one line without secrets or host details.")
		return false
	}
	d.completion.prefix = d.text
	d.text = d.attachments.prompt(d.text)
	return true
}

func (a *App) checkAICompletionReply(d *terminalAI, raw string) {
	if d.task != ai.Complete || d.candidate == "" {
		return
	}
	if !a.validAICompletion(d) || !d.completion.matches(d.candidate) {
		d.reply, d.candidate = ai.VisibleText(raw), ""
		d.err = a.tr("建议未保留原命令前缀。", "The suggestion does not extend the original prefix.")
	}
}

func (c *aiCompletion) matches(command string) bool {
	return c.prefix != "" && len(command) > len(c.prefix) && strings.HasPrefix(command, c.prefix) && ai.ValidCommand(command)
}

func (a *App) renderAICompletionActions(c *ui.Context, d *terminalAI) {
	completion := d.completion
	if completion.fromTerminal {
		if subtleButton(c, a.tr("复制后缀", "Copy Suffix"), 5, 9).Clicked() && completion.matches(d.candidate) && a.checkAIReview(d) {
			c.Services().WriteClipboard(d.candidate[len(completion.prefix):])
		}
		return
	}
	if !completion.accepted {
		if glowPrimaryButton(c, a.tr("采纳", "Accept"), 5, 12).Clicked() && completion.matches(d.candidate) && a.checkAIReview(d) {
			completion.draft, completion.accepted = d.candidate, true
		}
		return
	}
	valid := completion.matches(completion.draft)
	if applyDisabledButton(subtleButton(c, a.tr("复制", "Copy"), 5, 9), !valid).Clicked() {
		if valid && a.checkAIReview(d) {
			c.Services().WriteClipboard(completion.draft)
		}
		return
	}
	ready := valid && a.canStartAICommandDraft(d.pane, d.live)
	if applyDisabledButton(glowPrimaryButton(c, a.tr("填入", "Insert"), 5, 12), !ready).Clicked() &&
		ready && a.checkAIReview(d) && a.startAICommandDraft(d.pane, d.live, completion.draft) {
		a.closeTerminalAI()
	}
}
