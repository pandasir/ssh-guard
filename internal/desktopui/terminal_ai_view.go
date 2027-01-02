package desktopui

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"ssh-guard/internal/ai"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

func (a *App) generateCommand() { a.openTerminalAI(ai.Generate, "") }

func (a *App) aiTitle(task ai.Task) string {
	switch task {
	case ai.Complete:
		return a.tr("补全命令", "Complete Command")
	case ai.Explain:
		return a.tr("解释命令", "Explain Command")
	case ai.Diagnose:
		return a.tr("分析报错", "Analyze Error")
	case ai.Impact:
		return a.tr("分析影响", "Assess Impact")
	default:
		return a.tr("生成命令", "Generate Command")
	}
}

var selectionTasks = []ai.Task{ai.Explain, ai.Diagnose, ai.Impact}

// The terminal extensions come from the pinned MyGo patch. Never fall back to
// reading the whole scrollback or the clipboard when a selection is unavailable.
func terminalSelection(t *terminal.Terminal) string {
	if source, ok := any(t).(interface{ SelectionText() (string, bool) }); ok && t != nil {
		if text, selected := source.SelectionText(); selected {
			return text
		}
	}
	return ""
}

func selectionID(pane *SessionTab, text string) string {
	if text == "" {
		return ""
	}
	return fmt.Sprintf("%d-%d-%d-%x", pane.id, pane.localGen, pane.dialAttempt, sha256.Sum256([]byte(text)))
}

func (a *App) openAISelection(pane *SessionTab, task ai.Task, expectedID string) {
	text, reason := a.readAIOutput(pane, 0)
	if reason != "" {
		a.pushToast(a.aiTitle(task), reason, "error")
		return
	}
	if selectionID(pane, text) == expectedID {
		a.openTerminalAI(task, text)
	}
}

func (a *App) addTerminalAIMenu(opts *terminal.Options, id int, gen uint64) {
	ext, ok := any(opts).(interface{ SetContextMenuExtension(func(*ui.Menu, string)) })
	if !ok {
		return
	}
	ext.SetContextMenuExtension(func(m *ui.Menu, text string) {
		pane := a.activeSessionTab()
		if text == "" || !a.canAttachTerminal(pane) || pane.id != id || pane.localGen != gen || a.hasBlockingModal(pane) {
			return
		}
		// MyGo rebuilds the menu at selection time. Binding the item ID to the
		// selected bytes and connection invalidates actions after either changes.
		key := selectionID(pane, text)
		m.Separator()
		m.Submenu(a.tr("AI 分析", "Analyze with AI"), func(menu *ui.Menu) {
			for _, task := range selectionTasks {
				if menu.Item(a.aiTitle(task)).ID(string(task) + key).Chosen() {
					a.openAISelection(pane, task, key)
				}
			}
		})
	})
}

func (a *App) appendAIPaletteItems(items []paletteItem, pane *SessionTab) []paletteItem {
	items = append(items, paletteItem{
		id: "action:ai_settings", category: a.tr("设置", "Settings"), title: a.tr("AI 设置", "AI Settings"),
		keywords: "模型 model ollama api key", run: a.openAISettings,
	})
	if !a.canUseTerminalAI(pane) {
		return items
	}
	items = append(items, paletteItem{
		id: "action:ai_generate", category: "AI", title: a.aiTitle(ai.Generate),
		shortcut: a.paletteShortcut("⌘I", "Ctrl+Alt+I"), keywords: "ai 生成命令 generate command", run: a.generateCommand,
	})
	if a.canCompleteCommand(pane) {
		items = append(items, paletteItem{
			id: "action:ai_complete", category: "AI", title: a.aiTitle(ai.Complete),
			keywords: "ai 补全命令 前缀 complete command prefix", run: a.completeCommand,
		})
	}
	p := a.commandPalette
	if p == nil || p.aiSelection == "" || p.source != pane || !a.canAttachTerminal(pane) {
		return items
	}
	for _, task := range selectionTasks {
		items = append(items, paletteItem{
			id: "action:ai_" + string(task), category: "AI", title: a.aiTitle(task),
			keywords: "ai 选区 selection " + string(task),
			run:      func() { a.openAISelection(pane, task, p.aiSelection) },
		})
	}
	return items
}

func (a *App) renderTerminalAI(c *ui.Context, pane ui.Rect) {
	d := a.aiTerminal
	if !a.currentAI(d) {
		a.closeTerminalAI()
		return
	}
	a.pollAI(d)
	if a.aiTerminal != d {
		return
	}
	palette := colors(c)
	// Position relative to the original pane. A transparent modal backdrop
	// keeps tab traversal and text input out of all terminal views.
	windowW, windowH := c.Size()
	width := min(660, windowW-24, max(380, pane.W-24))
	// Center within the source pane so bottom-center notifications stay clear
	// of the command buttons on either end of a wide terminal.
	left := max(12, min(pane.X+(pane.W-width)/2, windowW-width-12))
	bottom := max(12, min(windowH-300, windowH-pane.Y-pane.H+12))
	if d.completion != nil {
		bottom = max(12, min(bottom, windowH-390))
	}
	open := true
	modal := ui.DialogBase(c.Key(d), &open, func(_, panel ui.Element) {
		panel.Absolute().Bottom(bottom).Left(left).Width(width).
			Padding(12).Gap(8).Background(palette.ModalBg).Border(1, palette.BorderStrong).Radius(10).
			Shadow(0, 8, 30, 0, ui.RGBA(0, 0, 0, 0.32))
		ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Text(c, "AI · "+a.aiTitle(d.task)).FontSize(13).Bold().TextColor(palette.TextPrimary).SingleLine()
			if d.preview {
				target := d.settings.Model + " · " + d.settings.BaseURL
				ui.Text(c, target).FontSize(12).TextColor(palette.TextSecondary).SingleLine().TruncateMiddle().Tooltip(target).Grow(1).Shrink(1)
			} else {
				ui.Box(c).Grow(1)
			}
			if d.completion == nil && d.request == nil {
				if a.canDiagnose(d.pane) && d.pane.agent == nil && subtleButton(c, a.tr("排查", "Diagnose"), 3, 8).Clicked() {
					a.expandInline(d, true)
					return
				}
				if subtleButton(c, a.tr("展开对话", "Expand chat"), 3, 8).Clicked() {
					a.expandInline(d, false)
					return
				}
			}
			if subtleButton(c, "×", 1, 7).Label(a.tr("关闭 AI 助手", "Close AI Assistant")).Clicked() {
				a.dismissTerminalAI(d)
			}
		})
		if a.aiTerminal != d {
			return
		}
		errorBanner(c, d.err)
		if d.request != nil || d.reply != "" || d.candidate != "" || d.stopped {
			a.renderAIReply(c, d, min(236, max(58, pane.H-218)), width)
			return
		}
		label := a.tr("输入需求", "Describe the command")
		button := a.tr("预览", "Preview")
		if d.completion != nil {
			label = a.tr("命令前缀", "Command prefix")
		}
		if d.preview {
			label = a.tr("发送内容", "Message to send")
			button = a.tr("发送", "Send")
		}
		field := ui.TextArea(c.Key(label), &d.text).FillWidth().MinHeight(60).
			Height(min(128, max(60, pane.H/6))).Label(label).Placeholder(label).AutoFocus()
		if d.focus {
			field.Focus()
			d.focus = false
		}
		if field.Changed() {
			a.touchActivity()
			d.err = ""
			if d.completion != nil && !d.preview && d.text != d.completion.prefix {
				d.completion.fromTerminal = false
			}
		}
		if d.completion != nil && !d.preview {
			a.renderAIAttachments(c, d.pane, &d.attachments)
		}
		ui.Row(c).Justify(ui.End).AlignItems(ui.Center).Gap(8).Children(func() {
			if d.completion != nil {
				if d.preview {
					if subtleButton(c, a.tr("编辑前缀", "Edit Prefix"), 5, 10).Clicked() {
						d.preview, d.text, d.focus, d.err = false, d.completion.prefix, true, ""
						return
					}
				} else if prefix := a.completionPrefix(d); prefix != "" && !d.completion.fromTerminal {
					if subtleButton(c, a.tr("使用当前输入", "Use Current Input"), 5, 10).Clicked() && a.checkAIReview(d) {
						d.text, d.focus, d.err = prefix, true, ""
						d.completion.prefix, d.completion.fromTerminal = prefix, true
						return
					}
				}
			}
			disabled := strings.TrimSpace(d.text) == ""
			if applyDisabledButton(glowPrimaryButton(c, button, 5, 14), disabled).Clicked() && !disabled {
				a.touchActivity()
				if d.preview {
					a.sendAI(d)
				} else {
					a.previewAI(d)
				}
				c.After(time.Millisecond)
			}
		})
	})
	if modal.Dismissed() {
		a.dismissTerminalAI(d)
	}
}

func (a *App) renderAIReply(c *ui.Context, d *terminalAI, height, width float32) {
	busy := d.request != nil
	if d.reply != "" {
		lines := strings.Count(d.reply, "\n") + 1 + len(d.reply)/75
		ui.TextArea(c.Key("ai-response"), &d.reply).ReadOnly(true).FillWidth().MinHeight(40).
			Height(min(height, 22*float32(lines)+14)).Label(a.tr("AI 回复", "AI Response"))
	} else if busy {
		ui.Text(c, a.tr("生成中…", "Generating…")).TextColor(colors(c).TextSecondary)
	}
	if busy {
		c.After(40 * time.Millisecond)
		ui.Row(c).Justify(ui.End).Children(func() {
			if subtleButton(c, a.tr("停止生成", "Stop"), 5, 10).Clicked() {
				d.request.cancel()
				d.request = nil
				d.stopped = true
			}
		})
		return
	}
	if d.stopped && d.err == "" {
		ui.Text(c, a.tr("已停止", "Stopped")).TextColor(colors(c).TextSecondary)
	}
	if d.completion != nil && d.completion.accepted {
		ui.TextArea(c.Key("completion-draft"), &d.completion.draft).Font("monospace").FillWidth().Height(64).
			AutoFocus().Label(a.tr("补全草稿", "Completion draft"))
	} else if d.candidate != "" {
		ui.TextArea(c.Key("ai-command"), &d.candidate).ReadOnly(true).Font("monospace").FillWidth().MinHeight(38).
			Height(min(94, float32(38+20*(len(d.candidate)/65)))).Label(a.tr("建议命令", "Suggested Command"))
	}
	actions := ui.Row(c).AlignItems(ui.Center).Gap(6)
	if width < 540 {
		actions.Wrap()
	}
	actions.Children(func() {
		if subtleButton(c, a.tr("重新预览", "Review Again"), 5, 9).Clicked() {
			if d.completion != nil {
				d.completion.accepted, d.completion.draft = false, ""
			}
			d.reply, d.err, d.candidate = "", "", ""
			d.stopped, d.focus = false, true
			return
		}
		if d.candidate == "" {
			return
		}
		ui.Box(c).Grow(1)
		if d.completion != nil {
			a.renderAICompletionActions(c, d)
			return
		}
		if subtleButton(c, a.tr("复制", "Copy"), 5, 9).Clicked() {
			if a.checkAIReview(d) {
				c.Services().WriteClipboard(d.candidate)
			}
			return
		}
		if subtleButton(c, a.tr("保存片段", "Save Snippet"), 5, 9).Clicked() {
			a.saveAICommand(d)
			return
		}
		ready := a.canStartAICommandDraft(d.pane, d.live)
		fill := applyDisabledButton(glowPrimaryButton(c, a.tr("填入", "Insert"), 5, 12), !ready)
		if !ready {
			fill.Tooltip(a.tr("需单个空闲的 SSH 提示符（OSC 133）", "Requires an idle SSH prompt (OSC 133) with sync input off"))
		}
		if fill.Clicked() && ready && a.checkAIReview(d) && a.startAICommandDraft(d.pane, d.live, d.candidate) {
			a.closeTerminalAI()
		}
	})
}
