package desktopui

import (
	"slices"
	"strings"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
)

// The path and revisions bind local actions. Only the reviewed text and task
// are included in the model request.
type sftpAIReview struct {
	forRemediation       bool
	open                 bool
	settings             store.AISettings
	sources              []aiSource
	live                 *sshproxy.LiveSession
	revision             *sshproxy.RemoteTextRevision
	path                 string
	epoch, version       uint64
	selection            codeeditor.Selection
	action               ai.ConfigAction
	task, text, original string
	request              *aiRequest
	nextCheck            time.Time
	reply, err           string
	diff                 *sftpAIDiff
}

func (a *App) openSFTPAIReview(tab *SessionTab, panel *remoteFilePanel, editor *remoteTextEditor) {
	if !a.remoteEditorCurrent(tab, panel, editor) || editor.review != nil || editor.revision == nil || editor.view.ReadOnly ||
		editor.loading || editor.saving || editor.needsReopen || editor.confirmDiscard || editor.size() > sshproxy.MaxRemoteTextBytes {
		return
	}
	settings, sources, reason := a.aiAccess(tab)
	if reason != "" {
		editor.message = reason
		return
	}
	selections := editor.view.Selections()
	if len(selections) != 1 || selections[0].Empty() {
		editor.message = a.tr("请选中一段连续的配置。", "Select one continuous block of configuration.")
		return
	}
	sel := selections[0]
	snapshot := editor.content.Snapshot()
	lineEnd := snapshot.LineEnd(snapshot.LineOf(sel.End() - 1))
	local := snapshot.Slice(0, max(sel.End(), lineEnd))
	if err := ai.CheckConfigSelection(local, sel.Start(), sel.End()); err != nil {
		editor.message = a.aiRequestError(err)
		return
	}
	raw := local[sel.Start():sel.End()]
	text, err := a.aiRedact(raw, sources)
	if err != nil {
		editor.message = a.aiRequestError(err)
		return
	}
	d := &sftpAIReview{
		open: true, settings: settings, sources: sources, live: panel.live,
		revision: editor.revision, path: editor.path, epoch: a.unlockEpoch.Load(),
		version: snapshot.Version(), selection: sel, text: text,
	}
	if raw == text && !strings.ContainsAny(text, "⟦⟧") {
		d.original = text
	}
	a.touchActivity()
	editor.review, editor.message = d, ""
}

func (editor *remoteTextEditor) closeAIReview() {
	if d := editor.review; d != nil {
		if d.request != nil {
			d.request.cancel()
		}
		if d.diff != nil {
			d.diff.clear()
		}
		*d = sftpAIReview{}
		editor.review = nil
	}
}

func (d *sftpAIReview) canRevise() bool {
	return d.original != "" && d.text == d.original
}

// Check the cheap editor binding on each frame. Re-read the route and policy
// before every action, on completion and periodically during long requests.
func (a *App) checkSFTPAIReview(tab *SessionTab, panel *remoteFilePanel, editor *remoteTextEditor, d *sftpAIReview, force bool) bool {
	if editor.review != d {
		return false
	}
	valid := a.aiPaneAvailable(tab) && a.remoteEditorCurrent(tab, panel, editor) &&
		d.epoch == a.unlockEpoch.Load() && panel.live == d.live && editor.revision == d.revision &&
		editor.path == d.path && editor.content.Version() == d.version && editor.view.Selection() == d.selection &&
		!editor.saving && !editor.needsReopen
	if valid && (force || time.Now().After(d.nextCheck)) {
		settings, sources, reason := a.aiAccess(tab)
		valid = reason == "" && settings.Revision == d.settings.Revision && slices.Equal(sources, d.sources)
		d.nextCheck = time.Now().Add(time.Second)
	}
	if !valid {
		editor.closeAIReview()
		editor.message = a.tr("文件、连接或 AI 设置已变更，请重新选取内容。", "File, connection or AI settings changed. Select the text again.")
	}
	return valid
}

func (a *App) sendSFTPAIReview(tab *SessionTab, panel *remoteFilePanel, editor *remoteTextEditor, d *sftpAIReview) {
	if d.request != nil || d.diff != nil || !a.checkSFTPAIReview(tab, panel, editor, d, true) {
		return
	}
	if strings.TrimSpace(d.text) == "" || strings.ContainsAny(d.task, "\r\n") {
		d.err = a.tr("请填写单行要求并保留配置文本。", "Use a single-line request and include configuration text.")
		return
	}
	prompt := d.text
	if d.task != "" {
		prompt = d.task + "\n\n" + prompt
	}
	clean, err := a.aiRedact(prompt, d.sources)
	if err != nil {
		d.err = a.aiRequestError(err)
		return
	}
	if clean != prompt {
		if d.task == "" {
			d.text = clean
		} else {
			d.task, d.text, _ = strings.Cut(clean, "\n\n")
		}
		d.err = a.tr("已更新脱敏预览，请核对后发送。", "Redaction updated. Review before sending.")
		return
	}
	if d.action == ai.ReviseConfig && !d.canRevise() {
		d.err = a.tr("请缩小选区或改用解释。", "Narrow the selection or choose Explain.")
		return
	}
	system := d.action.SystemPrompt(a.isEnglish(), d.task != "")
	d.request, err = a.startModelRequest(d.settings, system, clean)
	d.err = a.aiRequestError(err)
}

func (a *App) pollSFTPAIReview(tab *SessionTab, panel *remoteFilePanel, editor *remoteTextEditor, d *sftpAIReview) {
	raw, done, err := d.request.snapshot()
	if done && !a.checkSFTPAIReview(tab, panel, editor, d, true) {
		return
	}
	if done {
		d.request = nil
	}
	if err != nil {
		d.reply, d.err = "", a.aiRequestError(err)
		return
	}
	if d.action != ai.ReviseConfig {
		d.reply = ai.VisibleText(raw)
		return
	}
	if done {
		replacement, ok := ai.ConfigReplacement(raw)
		switch {
		case !ok || !d.canRevise():
			d.err = a.tr("修订内容无效，请重新检查选区。", "Invalid replacement. Review your selection.")
		case replacement == d.original:
			d.reply = a.tr("所选内容没有变化。", "No changes to the selection.")
		default:
			d.diff = newSFTPAIDiff(d.original, replacement)
		}
	}
}

func (a *App) renderSFTPAIReview(c *ui.Context, tab *SessionTab, panel *remoteFilePanel, editor *remoteTextEditor) {
	d := editor.review
	if !a.checkSFTPAIReview(tab, panel, editor, d, false) {
		return
	}
	if d.request != nil {
		a.pollSFTPAIReview(tab, panel, editor, d)
		if editor.review != d {
			return
		}
	}
	w, h := c.Size()
	height := min(320, max(80, h-340))
	modal := ui.DialogBase(c.Key(d), &d.open, func(backdrop, body ui.Element) {
		styleModalPanel(c, backdrop, body, min(790, w-32))
		body.MaxHeightPercent(94)
		a.modalHeader(c, a.tr("AI 审阅", "AI Review"), editor.closeAIReview)
		if editor.review != d {
			return
		}
		target := d.settings.Model + " · " + d.settings.BaseURL
		ui.Text(c, target).FontSize(12).TextColor(colors(c).TextSecondary).SingleLine().TruncateMiddle().Tooltip(target)
		switch {
		case d.diff != nil:
			d.diff.render(c, a, height)
		case d.reply != "":
			ui.TextArea(c.Key("answer"), &d.reply).ReadOnly(true).FillWidth().Height(height).Label(a.tr("AI 回复", "AI Response"))
		case d.request != nil:
			ui.Text(c, a.tr("生成中…", "Generating…")).TextColor(colors(c).TextSecondary)
		default:
			a.renderSFTPAIPreview(c, d, height)
		}
		errorBanner(c, d.err)
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			if subtleButton(c, a.tr("返回编辑器", "Back to Editor"), 5, 10).Clicked() {
				editor.closeAIReview()
				return
			}
			ui.Box(c).Grow(1)
			switch {
			case d.request != nil:
				c.After(40 * time.Millisecond)
				if subtleButton(c, a.tr("停止生成", "Stop"), 5, 10).Clicked() {
					d.request.cancel()
					d.request, d.reply = nil, ""
				}
			case d.diff != nil:
				disabled := !slices.Contains(d.diff.selected, true)
				handoff := d.forRemediation && applyDisabledButton(subtleButton(c, a.tr("采纳并交给任务", "Accept in Agent"), 5, 9), disabled).Clicked()
				apply := applyDisabledButton(glowPrimaryButton(c, a.tr("应用所选", "Apply Selected"), 5, 12), disabled).Clicked()
				if (handoff || apply) && !disabled &&
					a.checkSFTPAIReview(tab, panel, editor, d, true) {
					if d.diff.apply(editor.content, d.selection, d.version) {
						editor.closeAIReview()
						if handoff {
							a.handOffRepairEditor(tab, panel, editor)
						}
					} else {
						d.err = a.tr("请检查所选修改，文件须为不超过 1 MiB 的 UTF-8 文本。", "Check the changes. The file must be UTF-8 text up to 1 MiB.")
					}
				}
			case d.reply != "":
				if subtleButton(c, a.tr("重新预览", "Review Again"), 5, 10).Clicked() {
					d.reply = ""
				}
			default:
				if tab.agent == nil && supportsBackground(tab.host) && subtleButton(c, a.tr("引用到排查", "Use in diagnosis"), 5, 10).Clicked() && a.checkSFTPAIReview(tab, panel, editor, d, true) {
					a.attachAgentExcerpt(tab, panel, editor, d)
					return
				}
				if glowPrimaryButton(c, a.tr("发送", "Send"), 5, 12).Clicked() {
					a.sendSFTPAIReview(tab, panel, editor, d)
					c.Invalidate()
				}
			}
		})
	})
	if modal.Dismissed() && editor.review == d {
		editor.closeAIReview()
	}
}

func (a *App) renderSFTPAIPreview(c *ui.Context, d *sftpAIReview, height float32) {
	if d.action == ai.ReviseConfig && !d.canRevise() {
		d.action = ai.ExplainConfig
	}
	ui.RadioGroup(c.Key("action"), func() {
		ui.Radio(c, &d.action, ai.ExplainConfig, a.tr("解释", "Explain"))
		ui.Radio(c, &d.action, ai.CheckConfig, a.tr("检查", "Check"))
		ui.Radio(c, &d.action, ai.ReviseConfig, a.tr("修订", "Revise")).Disabled(!d.canRevise()).
			Tooltip(a.tr("修订需使用原文。选区已脱敏或编辑时请缩小范围。", "Revisions require the original text. Narrow redacted or edited selections."))
	}).Row().Gap(18)
	ui.TextInput(c.Key("task"), &d.task).Label(a.tr("要求", "Request")).Placeholder(a.tr("补充要求（可选）", "Additional request (optional)")).AutoFocus()
	ui.TextArea(c.Key("preview"), &d.text).FillWidth().Height(height).Label(a.tr("发送内容", "Message to send"))
}
