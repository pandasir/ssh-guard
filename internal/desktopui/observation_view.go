package desktopui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

var iconObservation = workspaceIcon("<circle cx=\"12\" cy=\"13\" r=\"8\"/><path d=\"M9 2h6M12 2v3m5 2 2-2M12 9v4l3 2\"/>")

type observationView struct {
	sources                   *fleetSources
	settings                  store.AISettings
	form                      observationForm
	record                    store.RemediationAudit
	review                    *observationPlan
	task                      *observationTask
	template, err, expanded   string
	open, useRelease          bool
	selected, host, reference string
	revealed                  string
	model                     observationModel
	report                    string
	export                    *fleetExport
	notified                  int
	guardNotice               string
	ended                     bool
	nextCheck                 time.Time
	toasts                    []string
}

func (a *App) newObservation(source *fleetSources, settings store.AISettings, form observationForm) *observationView {
	d := &observationView{sources: source, settings: settings, form: form, open: true, host: source.targets[0].alias}
	a.observation = d
	a.touchActivity()
	return d
}

func (a *App) closeObservation(d *observationView) {
	if d == nil || d.sources == nil {
		return
	}
	if a.observation == d {
		a.observation = nil
	}
	a.observations = slices.DeleteFunc(a.observations, func(o *observationView) bool { return o == d })
	d.sources.revoked.Store(true)
	if d.task != nil {
		d.task.close()
	}
	d.model.close()
	d.cancelExport()
	a.observationToasts = append(a.observationToasts, d.toasts...)
	*d = observationView{}
}

func (a *App) hideObservation() {
	d := a.observation
	if d == nil {
		return
	}
	if d.task == nil {
		a.closeObservation(d)
		if a.aiChat != nil {
			a.aiChat.focus = true
		}
		return
	}
	d.open = false
	a.observation = nil
}

func (a *App) closePaneObservations(p *SessionTab) {
	if p == nil || p.conn == nil {
		return
	}
	bound := func(d *observationView) bool {
		return slices.ContainsFunc(d.sources.live, func(t *fleetTarget) bool { return p.conn == t.conn })
	}
	if d := a.observation; d != nil && d.task == nil && bound(d) {
		a.closeObservation(d)
	}
	for _, d := range slices.Clone(a.observations) {
		if bound(d) {
			a.closeObservation(d)
		}
	}
}

func (a *App) clearObservations() {
	a.hideObservation()
	for len(a.observations) > 0 {
		a.closeObservation(a.observations[0])
	}
}

func (a *App) showObservations() {
	if len(a.observations) == 0 || a.hasBlockingModal(a.activeSessionTab()) {
		return
	}
	d := a.observations[len(a.observations)-1]
	for _, candidate := range a.observations {
		if len(candidate.task.snapshot(time.Now()).guards) > 0 {
			d = candidate
			break
		}
	}
	a.observation = d
	d.open = true
	a.touchActivity()
}

func (a *App) observationTitle(d *observationView) string {
	if len(d.sources.targets) > 1 {
		return a.trf("同期观察 · %d 台", "Compare over time · %d hosts", len(d.sources.targets))
	}
	return a.tr("限时观察 · ", "Timed observation · ") + d.sources.targets[0].host.Name
}

func (a *App) notifyObservation(c *ui.Context, d *observationView, description, host, evidence string) {
	taskID := d.task.id
	id := fmt.Sprintf("%s-%d", taskID, len(d.toasts))
	d.toasts = append(d.toasts, id)
	c.AddToast(ui.Toast{ID: id, Title: a.tr("观察任务", "Observations"), Description: description, Type: "info", Timeout: 8 * time.Second, Action: a.tr("查看", "View"), OnAction: func() {
		if !a.unlocked || a.hasSecurityPromptOpen(a.activeSessionTab()) || a.hasBlockingDialog(a.activeSessionTab()) && a.observation == nil {
			return
		}
		for _, candidate := range a.observations {
			if candidate.task.id != taskID || !a.observationSourceCurrent(candidate.sources) {
				continue
			}
			if a.observation != nil && a.observation != candidate {
				a.hideObservation()
			}
			a.observation = candidate
			candidate.open = true
			if evidence != "" {
				candidate.host, candidate.selected = host, evidence
				candidate.model.open = false
				candidate.cancelExport()
				candidate.report = ""
			}
			a.touchActivity()
			return
		}
	}})
}

func (a *App) pollObservations(c *ui.Context) {
	for _, id := range a.observationToasts {
		c.CloseToast(id)
	}
	a.observationToasts = nil
	now := time.Now()
	if d := a.observation; d != nil && d.task == nil && now.After(d.nextCheck) {
		d.nextCheck = now.Add(time.Second)
		if !a.observationSourceCurrent(d.sources) {
			a.closeObservation(d)
		}
	}
	for _, d := range slices.Clone(a.observations) {
		t := d.task
		c.After(500 * time.Millisecond)
		if !a.unlocked || !a.aiEnabled || d.sources.revoked.Load() {
			a.closeObservation(d)
			continue
		}
		if now.After(d.nextCheck) {
			d.nextCheck = now.Add(time.Second)
			if !a.observationSourceCurrent(d.sources) {
				a.closeObservation(d)
				continue
			}
		}
		s := t.snapshot(now)
		if s.closed {
			a.closeObservation(d)
			continue
		}
		a.pollObservationModel(d, s.report)
		a.pollObservationExport(d)
		if a.hasSecurityPromptOpen(a.activeSessionTab()) {
			continue
		}
		if len(s.guards) > 0 && a.observation != d && s.guards[0].id != d.guardNotice {
			g := s.guards[0]
			d.guardNotice = g.id
			a.notifyObservation(c, d, g.host+a.tr(" · 命令守卫等待确认", " · Command guard needs approval"), g.host, "")
		}
		for d.notified < len(s.report.Events) {
			event := s.report.Events[d.notified]
			d.notified++
			if s.report.Reason != "" && s.report.Reason != "completed" {
				continue
			}
			text := event.Host + " · " + ai.ObservationMetricName(event.Metric, a.isEnglish()) + a.tr("异常", " alert")
			a.notifyObservation(c, d, text, event.Host, event.FirstID)
		}
		if s.report.Reason != "" && !d.ended {
			d.ended = true
			if t.plan.form.notifyEnd && s.report.Reason != "stopped" {
				a.notifyObservation(c, d, ai.ObservationStatusText(s.report.Reason, a.isEnglish()), "", "")
			}
		}
	}
}

func (a *App) renderObservation(c *ui.Context) {
	d := a.observation
	if d == nil || a.hasSecurityPromptOpen(a.activeSessionTab()) {
		return
	}
	c.After(500 * time.Millisecond)
	width, height := c.Size()
	modal := ui.DialogBase(c.Key(d), &d.open, func(backdrop, body ui.Element) {
		styleModalPanel(c, backdrop, body, min(width-28, 724))
		preferred := float32(626)
		if d.task == nil {
			preferred = 368
			if d.form.service || d.form.config || d.form.http {
				preferred += 52
			}
			if d.form.config {
				preferred += 55
			}
			if d.form.http {
				preferred += 134
			}
			if d.template != "" || validRelease(d.record) {
				preferred += 42
			}
			if d.review != nil {
				preferred = min(626, float32(340+116*len(d.review.checks)+26*len(d.sources.targets)))
			}
		}
		body.Height(min(height-34, preferred)).Padding(18).Gap(10)
		a.modalHeader(c, a.observationTitle(d), func() { d.open = false })
		if !d.open {
			return
		}
		errorBanner(c, d.err)
		switch {
		case d.task == nil && d.review == nil:
			a.renderObservationForm(c, d)
		case d.task == nil:
			a.renderObservationReview(c, d)
		default:
			a.renderObservationTask(c, d, d.task.snapshot(time.Now()))
		}
	})
	if a.observation == d && (!d.open || modal.Dismissed()) {
		a.hideObservation()
	}
}

func (a *App) renderObservationTask(c *ui.Context, d *observationView, s observationSnapshot) {
	if s.closed {
		return
	}
	active := s.report.Reason == ""
	ui.Row(c).AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
		if len(a.observations) > 1 {
			ui.PopoverMenuButton(c, a.tr("观察任务", "Observations"), func(menu *ui.Menu) {
				for _, o := range a.observations {
					name := a.observationTitle(o) + " · " + o.task.timelineStart().Format("15:04:05")
					if menu.Item(name).ID(o.task.id).Radio(o == d).Chosen() {
						d.open = false
						a.observation = o
						o.open = true
					}
				}
			})
		}
		state := ai.ObservationStatusText(s.report.Reason, a.isEnglish())
		if active {
			state = a.tr("观察中", "Observing")
			if s.waiting {
				state = a.tr("等待发布", "Wait for release")
			}
			if s.paused {
				state = a.tr("已暂停", "Paused")
			}
		}
		ui.Text(c, state).TextColor(colors(c).TextPrimary).Bold()
		limit := fmt.Sprintf("%s – %s · %s / %s", s.started.Local().Format("15:04:05"), s.deadline.Local().Format("15:04:05"), formatByteSize(int64(s.used)), formatByteSize(int64(d.task.plan.bytes)))
		ui.Text(c, a.trf("%d 个样本", "%d samples", len(s.report.Samples))).Tooltip(limit).TextColor(colors(c).TextSecondary)
		if active {
			ui.Text(c, a.tr("截止 ", "Until ")+s.deadline.Local().Format("15:04:05")).Tooltip(limit).TextColor(colors(c).TextSecondary)
		}
		ui.Spacer(c)
		if active {
			if s.waiting && !s.paused && glowPrimaryButton(c, a.tr("标记发布", "Mark release"), 5, 10).Clicked() {
				d.task.mark(time.Now())
				a.touchActivity()
			}
			label := a.tr("暂停", "Pause")
			if s.paused {
				label = a.tr("继续", "Resume")
			}
			if subtleButton(c, label, 5, 10).Clicked() {
				d.task.setPaused(!s.paused, time.Now())
				d.model.close()
				a.touchActivity()
			}
			if dangerActionButton(c, a.tr("停止观察", "Stop observation"), 5, 10).Clicked() {
				d.task.stop()
				d.model.close()
				a.touchActivity()
			}
		}
		if subtleButton(c, a.tr("收起", "Hide"), 5, 10).Clicked() {
			d.open = false
		}
	})
	if a.observation != d || !d.open {
		return
	}
	if len(s.guards) > 0 {
		g := s.guards[0]
		ui.Text(c, g.host+" · "+g.rule+" · "+g.expires.Local().Format("15:04:05")).FillWidth().TextColor(colors(c).Warn)
		command := g.command
		ui.TextArea(c.Key(g), &command).ReadOnly(true).FillWidth().Height(100).Font("monospace").Label(a.tr("实际操作", "Operation"))
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if subtleButton(c, a.tr("拒绝", "Deny"), 5, 12).Clicked() {
				d.task.answerGuard(g, false)
			}
			if glowPrimaryButton(c, a.tr("仅放行本次", "Allow once"), 5, 12).Clicked() && a.observationSourceCurrent(d.sources) {
				d.task.answerGuard(g, true)
			}
		})
		return
	}
	if d.model.open {
		a.renderObservationModel(c, d, s.report)
		return
	}
	if d.report != "" {
		a.renderObservationExport(c, d)
		return
	}
	a.renderObservationResults(c, d, s.report)
	ui.Row(c).Gap(7).AlignItems(ui.Center).Wrap().Children(func() {
		if subtleButton(c, a.tr("关闭任务", "Close task"), 5, 9).Clicked() {
			a.closeObservation(d)
			return
		}
		if !active && subtleButton(c, a.tr("摘要与导出", "Summary and export"), 5, 10).Clicked() {
			d.report = s.report.Markdown(a.isEnglish())
			d.err = ""
		}
		ui.Spacer(c)
		if len(s.report.Samples) == 0 {
			return
		}
		if subtleButton(c, a.tr("解读", "Interpret"), 5, 10).Clicked() {
			a.reviewObservationModel(d, s.report)
		}
		if glowPrimaryButton(c, a.tr("深入排查", "Investigate"), 5, 10).Clicked() {
			a.investigateObservation(d, s.report)
		}
	})
}

func (t *observationTask) timelineStart() time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.timeline.approved
}

func (a *App) observationTarget(d *observationView, host string) string {
	for _, target := range d.sources.targets {
		if host == target.alias {
			return host + " · " + target.host.Name
		}
	}
	return host
}

func (a *App) renderObservationResults(c *ui.Context, d *observationView, r ai.ObservationReport) {
	en := a.isEnglish()
	if len(r.Hosts) > 1 {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			for _, field := range []struct {
				name  string
				value *string
			}{{a.tr("目标", "Target"), &d.host}, {a.tr("参照", "Reference"), &d.reference}} {
				ui.Text(c, field.name).TextColor(colors(c).TextSecondary)
				label := a.observationTarget(d, *field.value)
				if label == "" {
					label = a.tr("选择参照", "Choose reference")
				}
				ui.PopoverMenuButton(c.Key(field.value), label, func(m *ui.Menu) {
					if field.value == &d.reference && m.Item(a.tr("移除参照", "Remove reference")).Chosen() {
						d.reference = ""
					}
					for _, host := range r.Hosts {
						if field.value == &d.reference && host == d.host {
							continue
						}
						if m.Item(a.observationTarget(d, host)).ID(host).Radio(*field.value == host).Chosen() {
							*field.value = host
							if field.value == &d.host {
								d.selected = ""
							}
							if d.host == d.reference {
								d.reference = ""
							}
						}
					}
				}).MaxWidth(240).Label(field.name)
			}
		})
	}
	if d.selected != "" {
		a.renderObservationEvidence(c, d, r)
		return
	}
	ui.Scroll(c.Key("observation-results")).Grow(1).Basis(0).MinHeight(0).Gap(8).Children(func() {
		if len(r.Samples) == 0 {
			ui.Text(c, a.tr("等待首个样本…", "Waiting for first sample…")).TextColor(colors(c).TextSecondary)
			return
		}
		for _, event := range r.Events {
			state := a.tr("已恢复", "Recovered")
			if event.Active {
				state = a.tr("异常", "Incident")
			}
			label := fmt.Sprintf("%s · %s · %s – %s · %s", event.Host, ai.ObservationMetricName(event.Metric, en), event.Started.Local().Format("15:04:05"), event.Ended.Local().Format("15:04:05"), state)
			if subtleButton(c.Key(event.FirstID+event.Metric), label, 5, 8).Clicked() {
				d.selected, d.host = event.FirstID, event.Host
				if d.reference == d.host {
					d.reference = ""
				}
			}
		}
		for _, comparison := range r.Comparisons() {
			title := ai.ObservationMetricName(comparison.Metric, en)
			if len(r.Hosts) > 1 {
				title += a.trf(" · 可比 %d/%d", " · Comparable %d/%d", comparison.Valid, comparison.Total)
			}
			if comparison.Metric == "http" && comparison.Requests > 0 && len(r.Hosts) > 1 {
				title += fmt.Sprintf(" · %.2f%% (%d/%d)", comparison.Percent, comparison.Errors, comparison.Requests)
			}
			ui.Text(c, title).TextColor(colors(c).TextPrimary).Bold()
			for _, row := range comparison.Rows {
				label := row.Text(en)
				if !row.After.FirstError.IsZero() {
					label = strings.Replace(label, row.After.FirstError.UTC().Format(time.RFC3339), row.After.FirstError.Local().Format("01-02 15:04:05"), 1)
				}
				if len(r.Hosts) > 1 {
					label = row.Host + " · " + label
				}
				button := ui.ButtonBase(c.Key(comparison.Metric+row.Host)).FillWidth().Padding(6, 8).Radius(6).Label(label).Disabled(row.FirstID == "")
				styleInventoryRow(c, button, false)
				button.Children(func() {
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, label).Grow(1).Shrink(1).TextColor(colors(c).TextPrimary)
						if row.FirstID != "" {
							ui.Icon(c, iconChevronRightSVG).Size(13, 13).TextColor(colors(c).TextMuted)
						}
					})
				})
				if button.Clicked() {
					d.host, d.selected = row.Host, row.FirstID
					if d.reference == d.host {
						d.reference = ""
					}
				}
			}
		}
		if len(r.Hosts) > 1 {
			ui.Text(c, a.tr("差异原因待核实", "Cause of differences unverified")).TextColor(colors(c).TextSecondary)
		}
	})
}

func (a *App) renderObservationEvidence(c *ui.Context, d *observationView, r ai.ObservationReport) {
	if subtleButton(c, a.tr("返回对比", "Back to comparison"), 4, 8).Clicked() {
		d.selected, d.revealed = "", ""
		return
	}
	ui.Scroll(c.Key("observed-evidence")).Grow(1).Basis(0).MinHeight(0).Gap(5).Children(func() {
		for _, s := range r.Samples {
			if s.Host != d.host && s.Host != d.reference {
				continue
			}
			title := strings.Join([]string{s.ID, a.observationTarget(d, s.Host), observationCheckTitle(a, s.Check), s.At.Local().Format("15:04:05")}, " · ")
			row := ui.ButtonBase(c.Key(s.ID)).FillWidth().Padding(8).Radius(6).Label(s.ID)
			if s.ID == d.selected && d.revealed != s.ID {
				row.ScrollIntoView()
				d.revealed = s.ID
			}
			styleInventoryRow(c, row, d.selected == s.ID)
			row.Children(func() {
				ui.Column(c).FillWidth().Gap(3).Children(func() {
					ui.Text(c, title).TextColor(colors(c).TextPrimary)
					ui.Text(c, s.Text(a.isEnglish())).FillWidth().TextColor(colors(c).TextSecondary)
					if s.ID == d.selected {
						ui.Text(c, s.Start.Local().Format("01-02 15:04:05")+" – "+s.End.Local().Format("15:04:05")).TextColor(colors(c).TextSecondary)
					}
				})
			})
			if row.Clicked() {
				d.selected = s.ID
				if s.Host != d.host {
					d.host, d.reference = d.reference, d.host
				}
			}
		}
	})
}

func (d *observationView) cancelExport() {
	if d.export != nil {
		d.export.cancel()
		d.export = nil
	}
}
