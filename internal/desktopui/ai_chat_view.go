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
	a.pollChat(d)
	if a.aiChat != d {
		return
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
			ui.Text(c, a.tr("AI 对话", "AI Chat")).FontSize(14).Bold().TextColor(palette.TextPrimary).Grow(1)
			if len(h.turns) > 0 || d.question != "" || d.request != nil {
				if subtleButton(c, a.tr("清空", "Clear"), 3, 8).Label(a.tr("清空对话", "Clear Chat")).Clicked() {
					clear(h.turns)
					h.turns = nil
					d.clearDraft()
					a.touchActivity()
				}
			}
			if iconToolButton(c, iconCloseSVG, a.tr("收起 AI 对话", "Close AI Chat"), false).Clicked() {
				a.dismissAIChat()
			}
		})
		if a.aiChat != d {
			return
		}
		switch {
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
		case d.preview != "":
			target := d.settings.Model + " · " + d.settings.BaseURL
			ui.Text(c, target).SingleLine().TruncateMiddle().Tooltip(target).TextColor(palette.TextSecondary).FontSize(12)
			ui.TextArea(c.Key("chat-preview"), &d.preview).ReadOnly(true).FillWidth().Grow(1).Basis(0).MinHeight(0).Label(a.tr("发送内容", "Message to send"))
			errorBanner(c, d.err)
			ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
				if subtleButton(c, a.tr("返回修改", "Edit"), 5, 10).Clicked() {
					d.preview, d.reviewedQuestion, d.err = "", "", ""
					d.focus = true
				}
				if glowPrimaryButton(c, a.tr("发送", "Send"), 5, 14).Clicked() {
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
		for i := range h.turns {
			turn := &h.turns[i]
			ui.Column(c.Key(i)).Gap(7).FillWidth().Children(func() {
				ui.Box(c).FillWidth().Padding(9, 10).Radius(8).Background(palette.Selection).Children(func() {
					ui.Text(c, turn.question).FontSize(13).TextColor(palette.TextPrimary)
				})
				ui.Text(c, turn.answer).FontSize(13).TextColor(palette.TextPrimary).FillWidth()
				check := ui.Checkbox(c, &d.useTurn[i], a.tr("引用本轮", "Include Turn")).
					Label(fmt.Sprintf("%s %d", a.tr("引用对话", "Include Turn"), i+1))
				if d.reveal && i == len(h.turns)-1 {
					check.ScrollIntoView()
				}
			})
		}
		d.reveal = false
	})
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
		if applyDisabledButton(glowPrimaryButton(c, a.tr("预览", "Preview"), 5, 14), strings.TrimSpace(d.question) == "").Clicked() {
			a.previewChat(d)
		}
	})
}
