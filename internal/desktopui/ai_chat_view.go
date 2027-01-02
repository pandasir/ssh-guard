package desktopui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const chatPanelWidth float32 = 364

func (a *App) chatDocked() bool {
	available := a.workspaceWidth - workspaceRailWidth
	if a.sidebarDocked {
		available -= a.sidebarWidth + 1
	}
	return available >= minTerminalWidth+chatPanelWidth && !a.hasFileDrawer() && a.monitor == nil
}

func (a *App) renderAIChat(c *ui.Context) {
	d := a.aiChat
	if !a.chatCurrent(d) {
		a.closeAIChat()
		return
	}
	a.pollMemory(c, d)
	if a.aiChat != d {
		return
	}
	a.pollChat(d)
	if a.aiChat != d {
		return
	}
	if d.pane.repair == nil {
		d.remediate = false
	}
	palette := colors(c)
	box := ui.Column(c.Key(d)).Width(min(chatPanelWidth, a.workspaceWidth-workspaceRailWidth)).
		FillHeight().Padding(12).Gap(10).Background(palette.ModalBg).
		BorderWidth(0, 0, 0, 1).BorderColor(palette.Divider)
	if !a.chatDocked() {
		box.Absolute().Right(0).Top(0).Bottom(0).ZIndex(2).Shadow(-4, 0, 18, 0, ui.RGBA(0, 0, 0, 0.22))
	}
	box.OnShortcut(0, ui.KeyEscape, a.dismissAIChat)
	box.Children(func() {
		h := d.pane.conversation
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			title := a.tr("AI 对话", "AI Chat")
			if d.diagnose {
				title = a.tr("单机排查", "Diagnosis")
			}
			if d.diagnose && (d.review != nil && d.review.plan.repair || d.pane.agent != nil && d.pane.agent.snapshot().plan.repair) {
				title = a.tr("Agent 复查", "Agent recheck")
			}
			if d.remediate {
				title = a.tr("变更审阅", "Change review")
			}
			ui.Text(c, title).FontSize(14).Bold().TextColor(palette.TextPrimary).Grow(1)
			if d.diagnose && !d.remediate && d.pane.repair == nil && d.review == nil && a.canDiagnose(d.pane) && d.pane.canReviewChange() {
				if subtleButton(c, "Agent", 3, 8).Clicked() {
					a.openRemediation(d.pane)
				}
			}
			if d.request == nil && a.canDiagnose(d.pane) {
				mode := a.tr("排查", "Diagnose")
				if d.diagnose {
					mode = a.tr("问答", "Ask")
				}
				if d.remediate {
					mode = a.tr("排查", "Diagnose")
				}
				if subtleButton(c, mode, 3, 8).Clicked() {
					a.selectAgentMode(d, d.remediate || !d.diagnose)
				}
			}
			if !d.diagnose && (len(h.turns) > 0 || d.question != "" || d.request != nil) {
				if subtleButton(c, a.tr("清空", "Clear"), 3, 8).Label(a.tr("清空对话", "Clear Chat")).Clicked() {
					clear(h.turns)
					h.turns = nil
					d.clearDraft()
					a.touchActivity()
				}
			}
			a.memoryMenu(c, d)
			if iconToolButton(c, iconCloseSVG, a.tr("收起 AI 对话", "Close AI Chat"), false).Clicked() {
				a.dismissAIChat()
			}
		})
		if a.aiChat != d {
			return
		}
		switch {
		case d.remediate && d.pane.repair != nil:
			a.renderRemediation(c, d, d.pane.repair)
		case d.diagnose && d.pane.repair != nil && d.pane.agent == nil:
			if glowPrimaryButton(c, a.tr("返回变更", "Review change"), 5, 9).Clicked() {
				a.openRemediation(d.pane)
			}
		case d.diagnose && d.review != nil:
			a.renderAgentScope(c, d)
		case d.diagnose && d.pane.agent != nil:
			a.renderAgentTask(c, d, d.pane.agent)
		case d.request != nil:
			c.After(40 * time.Millisecond)
			ui.Text(c, d.reviewedQuestion).SingleLine().TruncateMiddle().Tooltip(d.reviewedQuestion).TextColor(palette.TextPrimary)
			ui.TextArea(c.Key("chat-stream"), &d.partial).ReadOnly(true).FillWidth().Grow(1).Basis(0).MinHeight(0).
				Placeholder(a.tr("生成中…", "Generating…")).Label(a.tr("AI 回复", "AI Response"))
			ui.Row(c).Justify(ui.End).Children(func() {
				if subtleButton(c, a.tr("停止生成", "Stop"), 5, 10).Clicked() {
					d.stop()
					c.After(time.Millisecond)
				}
			})
		case d.preview != "" || d.memory != nil:
			a.renderMemoryReferences(c, d)
			if d.diagnose {
				return
			}
			target := d.settings.Model + " · " + d.settings.BaseURL
			ui.Text(c, target).SingleLine().TruncateMiddle().Tooltip(target).TextColor(palette.TextSecondary).FontSize(12)
			ui.TextArea(c.Key("chat-preview"), &d.preview).ReadOnly(true).FillWidth().Grow(1).Basis(0).MinHeight(0).Label(a.tr("发送内容", "Message to send"))
			errorBanner(c, d.err)
			ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
				if subtleButton(c, a.tr("返回修改", "Edit"), 5, 10).Clicked() {
					d.memory = nil
					d.comparison = nil
					d.preview, d.reviewedQuestion, d.err = "", "", ""
					d.focus = true
				}
				if applyDisabledButton(glowPrimaryButton(c, a.tr("发送", "Send"), 5, 14), d.preview == "").Clicked() {
					a.sendChat(d)
					c.After(time.Millisecond)
				}
			})
		default:
			a.renderChatComposer(c, d, h)
		}
	})
}

func (a *App) renderChatComposer(c *ui.Context, d *aiChatPanel, h *paneConversation) {
	palette := colors(c)
	ui.Scroll(c.Key("chat-turns")).Grow(1).Basis(0).MinHeight(0).Gap(8).Children(func() {
		count := len(h.turns)
		for i, turn := range h.turns {
			ui.Column(c.Key(i)).Gap(7).FillWidth().Children(func() {
				ui.Box(c).FillWidth().Padding(9, 10).Radius(8).Background(palette.Selection).Children(func() {
					ui.Text(c, turn.question).FontSize(13).TextColor(palette.TextPrimary)
				})
				ui.Text(c, turn.answer).FontSize(13).TextColor(palette.TextPrimary).FillWidth()
				if turn.command != "" {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						if subtleButton(c, a.tr("复制命令", "Copy command"), 4, 8).Clicked() && a.checkAIChat(d) {
							c.Services().WriteClipboard(turn.command)
						}
						if a.canStartAICommandDraft(d.pane, h.live) && subtleButton(c, a.tr("填入草稿", "Insert draft"), 4, 8).Clicked() && a.checkAIChat(d) {
							a.startAICommandDraft(d.pane, h.live, turn.command)
						}
					})
					if a.aiChat != d {
						return
					}
				}
				check := ui.Checkbox(c, &d.useTurn[i], a.tr("引用本轮", "Include Turn")).
					Label(fmt.Sprintf("%s %d", a.tr("引用对话", "Include Turn"), i+1))
				if d.reveal && i == len(h.turns)-1 {
					check.ScrollIntoView()
				}
			})
			// A command action can revalidate and remove expired turns.
			if a.aiChat != d || len(h.turns) != count {
				return
			}
		}
		d.reveal = false
	})
	if a.aiChat != d {
		return
	}
	errorBanner(c, d.err)
	a.renderAIAttachments(c, d.pane, &d.attachments)
	hint := a.tr("输入问题", "Ask a question")
	field := ui.TextArea(c.Key("chat-question"), &d.question).Label(hint).Placeholder(hint).Height(84).FillWidth()
	if d.focus {
		field.Focus()
		d.focus = false
	}
	if field.Changed() {
		a.touchActivity()
		d.err = ""
	}
	ui.Row(c).Justify(ui.End).Children(func() {
		label := a.tr("预览", "Preview")
		if d.diagnose {
			label = a.tr("核对排查范围", "Review checks")
			if subtleButton(c, a.tr("限时观察", "Observe"), 5, 10).Clicked() {
				a.openObservation(d.pane, d.question, nil)
				return
			}
			ui.Spacer(c)
		}
		if applyDisabledButton(glowPrimaryButton(c, label, 5, 14), strings.TrimSpace(d.question) == "").Clicked() {
			if d.diagnose {
				a.newAgentReview(d)
			} else {
				a.previewChat(d)
			}
		}
	})
}
