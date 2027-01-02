package desktopui

import (
	"fmt"
	"strings"
	"time"

	"ssh-guard/internal/ai"

	"github.com/egoist/mygo/ui"
)

func (a *App) agentStatus(s agentSnapshot) string {
	switch s.phase {
	case agentThinking:
		return a.tr("正在分析…", "Analyzing…")
	case agentChecking:
		return a.tr("正在检查 · ", "Checking · ") + a.agentCheckTitle(s.current)
	case agentReviewSend:
		return a.tr("核对发送内容", "Review request")
	case agentGuard:
		return a.tr("命令守卫", "Command guard")
	case agentPaused:
		return a.tr("已暂停", "Paused")
	case agentClarify:
		return a.tr("需要补充信息", "Input needed")
	default:
		if s.answer != "" && !s.verified {
			return a.tr("待核实", "Unverified")
		}
		return a.tr("排查结束", "Diagnosis ended")
	}
}

func (a *App) renderAgentTask(c *ui.Context, d *aiChatPanel, t *agentTask) {
	s := t.snapshot()
	if s.phase == agentInvalid {
		return
	}
	if s.phase == agentThinking || s.phase == agentChecking {
		c.After(80 * time.Millisecond)
	}
	v := &d.details
	if v.seq != s.seq {
		v.seq, v.prompt = s.seq, s.input.Prompt
		d.err = ""
	}
	palette := colors(c)
	ui.Text(c, s.plan.goal).FillWidth().SingleLine().TruncateMiddle().Tooltip(s.plan.goal).TextColor(palette.TextPrimary)
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Text(c, a.agentStatus(s)).Bold().Grow(1).TextColor(palette.TextPrimary)
		if len(s.sent) > 0 && subtleButton(c, a.trf("发送记录 %d", "Requests %d", len(s.sent)), 3, 7).Clicked() {
			v.showRequests = !v.showRequests
			v.selected = ""
		}
	})
	ui.Scroll(c.Key(t)).Grow(1).Basis(0).MinHeight(0).Gap(9).Children(func() {
		if v.showRequests {
			ui.Text(c, t.settings.Model+" · "+t.settings.BaseURL).FontSize(12).TextColor(palette.TextSecondary).FillWidth()
			for i, sent := range s.sent {
				title := fmt.Sprintf("%d", i+1)
				if subtleButton(c.Key(i), a.tr("第 ", "Request ")+title+a.tr(" 次发送", ""), 4, 8).Clicked() {
					v.selectItem(title)
				}
				if v.selected == title {
					ui.TextArea(c.Key(title), &sent).ReadOnly(true).FillWidth().Height(140).Label(a.tr("已发送", "Sent"))
				}
			}
		} else {
			for i, e := range s.steps {
				a.renderAgentEvidence(c.Key(i), t, s, v, i, e)
			}
		}
		if s.notice != "" {
			ui.Text(c, s.notice).FillWidth().TextColor(palette.Warn)
		}
		if s.phase == agentGuard {
			check, _ := s.plan.permission(s.current)
			ui.Text(c, t.sources.live[0].host.Name+" · "+s.guard).TextColor(palette.Warn).FillWidth()
			ui.TextArea(c.Key("guard"), &check.Operation).ReadOnly(true).Font("monospace").FillWidth().Height(140).Label(a.tr("实际操作", "Operation"))
		}
		if s.phase == agentReviewSend {
			ui.Text(c, t.settings.Model+" · "+t.settings.BaseURL).FontSize(12).TextColor(palette.TextSecondary).FillWidth()
			if ui.TextArea(c.Key(s.seq), &v.prompt).FillWidth().Height(66).Label(a.tr("本轮问题", "Question for this round")).Changed() {
				d.err = ""
				a.touchActivity()
			}
			for i, r := range s.input.Results {
				ui.Text(c, r.Call.Name+" · "+r.Call.ID).FontSize(12).TextColor(palette.TextSecondary)
				ui.TextArea(c.Key(i+100), &r.Content).ReadOnly(true).FillWidth().Height(76).Label(a.tr("脱敏结果 ", "Redacted result ") + r.Call.ID)
			}
		}
		if s.phase == agentFinished || s.phase == agentClarify {
			if finding := agentPortMismatch(s.steps, t.english); finding != "" {
				ui.Text(c, finding).FillWidth().TextColor(palette.Warn)
			} else if match := currentPortMatch(s.steps, t.english); t.sources.memory != nil && match != "" {
				ui.Text(c, match).FillWidth().TextColor(palette.TextPrimary)
			}
		}
		if s.answer != "" {
			ui.Text(c, s.answer).TextColor(palette.TextPrimary).FillWidth()
		}
	})
	if (s.autoSending || s.plan.autoLimit > s.automatic) && s.phase != agentFinished {
		if subtleButton(c, a.tr("取消自动发送", "Revoke automatic sending"), 4, 8).Clicked() {
			t.revoke()
		}
	}
	errorBanner(c, d.err)
	ui.Row(c.Key(s.seq)).AlignItems(ui.Center).Gap(6).FillWidth().Wrap().Children(func() {
		if s.phase != agentFinished {
			if subtleButton(c, a.tr("停止任务", "Stop task"), 5, 9).Clicked() {
				t.stop(false)
				return
			}
		}
		ui.Box(c).Grow(1)
		switch s.phase {
		case agentReviewSend:
			if subtleButton(c, a.tr("暂停", "Pause"), 5, 9).Clicked() {
				t.pause(s.seq)
				return
			}
			if glowPrimaryButton(c, a.tr("发送", "Send"), 5, 12).Clicked() {
				text, err := t.redact(v.prompt)
				switch {
				case err != nil || strings.TrimSpace(text) == "":
					d.err = a.aiRequestError(ai.ErrSensitive)
				case text != v.prompt:
					v.prompt = text
					d.err = a.tr("脱敏内容已更新，请核对。", "Review the updated redactions.")
				case !agentInputFits(text, s.input.Results):
					d.err = a.aiRequestError(ai.ErrPreviewSize)
				default:
					t.accept(s.seq, v.prompt)
				}
			}
		case agentGuard:
			if subtleButton(c, a.tr("拒绝", "Deny"), 5, 9).Clicked() {
				t.denyGuard(s.seq)
				return
			}
			if glowPrimaryButton(c, a.tr("仅放行本次", "Allow once"), 5, 10).Clicked() {
				t.accept(s.seq, "")
			}
		case agentClarify, agentPaused:
			if glowPrimaryButton(c, a.tr("复核并继续", "Review to resume"), 5, 12).Clicked() {
				a.reviewAgentAgain(d, t, s)
			}
		case agentFinished:
			if d.pane.repair != nil {
				if glowPrimaryButton(c, a.tr("返回变更", "Review change"), 5, 10).Clicked() {
					a.openRemediation(d.pane)
				}
				return
			}
			if subtleButton(c, a.tr("转到问答", "Ask"), 5, 9).Clicked() {
				a.followAgent(d, s, false)
				return
			}
			if subtleButton(c, a.tr("关闭任务", "Close task"), 5, 9).Clicked() {
				d.pane.closeAgent()
				d.details = agentDetails{}
				d.clearDraft()
				return
			}
			if len(s.steps) > 0 && glowPrimaryButton(c, a.tr("继续排查", "Follow up"), 5, 12).Clicked() {
				a.followAgent(d, s, true)
			}
		default:
			if subtleButton(c, a.tr("暂停", "Pause"), 5, 9).Clicked() {
				t.pause(s.seq)
			}
		}
	})
}

// Explicit follow-up creates a new review. Prior observations are removable
// references, never execution permissions or automatic-message history.
func (a *App) followAgent(d *aiChatPanel, s agentSnapshot, diagnose bool) {
	if !a.checkAIChat(d) || d.pane.agent == nil {
		return
	}
	selected := d.details.selected
	source := d.pane.agent.sources
	bound := source.memory != nil || len(source.comparisons) > 0
	if bound && !a.memoryCurrent(d.pane, source) {
		a.invalidateMemory(d.pane.host.ID)
		return
	}
	if diagnose {
		d.pane.closeAgent()
	}
	d.clearDraft()
	a.selectAgentMode(d, diagnose)
	if bound {
		d.priorMemory = source
	}
	if s.answer == "" {
		d.question = s.plan.goal
	} else {
		h := d.pane.conversation
		h.remember(s.plan.goal, s.answer)
		if bound {
			h.turns[len(h.turns)-1].memory = source
		}
		d.useTurn[len(h.turns)-1] = true
		d.reveal = true
	}
	for _, e := range s.steps {
		if e.stale || e.removed || e.auditError {
			continue
		}
		if result, err := e.result(); err == nil {
			text := result.Content
			if e.id == selected && e.output != "" {
				text += "\n" + e.output
			}
			a.addAIAttachment(d.pane, &d.attachments, aiAttachment{label: e.id + " · " + a.agentCheckTitle(e.name) + " · " + e.at.Format("15:04:05"), text: text})
		}
	}
	if diagnose {
		d.previousScope = s.plan.scope
	}
}

func (v *agentDetails) selectItem(id string) {
	if v.selected == id {
		v.selected = ""
	} else {
		v.selected = id
	}
}

func (a *App) renderAgentEvidence(c *ui.Context, t *agentTask, s agentSnapshot, v *agentDetails, index int, e agentEvidence) {
	label := e.id + " · " + a.agentCheckTitle(e.name)
	state := ai.FleetStatusText(e.status, a.isEnglish())
	switch {
	case e.removed:
		state = a.tr("已移除", "Removed")
	case e.stale:
		state = a.tr("已过时", "Stale")
	case e.auditError:
		state = a.tr("审计失败", "Audit failed")
	case e.truncated || e.facts["partial"] != 0:
		state = a.tr("部分结果", "Partial")
	}
	ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
		if subtleButton(c, label, 5, 8).Expanded(v.selected == e.id).Clicked() {
			v.selectItem(e.id)
		}
		ui.Box(c).Grow(1)
		color := colors(c).Warn
		if e.complete() {
			color = colors(c).Success
		}
		ui.Text(c, state).FontSize(12).TextColor(color)
	})
	if v.selected != e.id || e.removed {
		return
	}
	ui.Text(c, e.at.Format("15:04:05")+" · "+e.duration.Round(time.Millisecond).String()).FontSize(12).TextColor(colors(c).TextSecondary)
	text := strings.TrimSpace(e.output + "\n\n" + e.operation)
	ui.TextArea(c.Key(e.id), &text).ReadOnly(true).FillWidth().Height(142).Font("monospace").Label(a.tr("检查依据 ", "Evidence ") + e.id)
	if s.phase < agentFinished && !e.stale && subtleButton(c, a.tr("移除来源", "Remove source"), 4, 8).Clicked() {
		t.remove(s.seq, index)
	}
}
