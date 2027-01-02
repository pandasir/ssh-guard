package desktopui

import (
	"fmt"
	"strings"
	"time"

	"ssh-guard/internal/ai"

	"github.com/egoist/mygo/ui"
)

func (a *App) fleetTitle(page fleetPage) string {
	switch page {
	case fleetMessage:
		return a.tr("发送预览", "Review Request")
	case fleetAuthorization:
		return a.tr("授权只读检查", "Authorize Read-Only Checks")
	case fleetProgress:
		return a.tr("检查进度", "Check Progress")
	case fleetDetails:
		return a.tr("结果详情", "Result Details")
	case fleetSuggestions:
		return a.tr("分析与建议", "Analysis & Suggestions")
	case fleetReportPage:
		return a.tr("运维报告", "Operations Report")
	default:
		return a.tr("AI 排障", "AI Diagnostics")
	}
}

func (a *App) renderFleetDialog(c *ui.Context) {
	d := a.fleet
	if d == nil || a.observation != nil {
		return
	}
	if !a.aiEnabled || !a.unlocked || d.epoch != a.unlockEpoch.Load() {
		a.closeFleet()
		return
	}
	a.pollFleet(d)
	if a.fleet != d {
		return
	}
	// Authentication dialogs are rendered on top of the task. Background
	// checks may be waiting for an answer, so keep polling their channel.
	if d.running != nil || d.message != nil && d.message.request != nil || d.review != nil && d.review.prepared != nil || d.export != nil && d.export.writing != nil {
		c.After(50 * time.Millisecond)
	} else {
		c.After(time.Second)
	}
	if a.hasSecurityPromptOpen(a.activeSessionTab()) {
		return
	}
	width, height := c.Size()
	modal := ui.DialogBase(c.Key(d), &d.open, func(backdrop, body ui.Element) {
		styleModalPanel(c, backdrop, body, min(width-28, 750))
		panelHeight := min(height-36, 560)
		if d.page == fleetOverview {
			rows := max(len(d.hosts), len(d.latest))
			panelHeight = min(panelHeight, max(310, 228+float32(rows)*38))
		}
		body.Height(panelHeight).Padding(18).Gap(12)
		a.modalHeader(c, a.fleetTitle(d.page), func() { d.open = false })
		if !d.open {
			return
		}
		errorBanner(c, d.err)
		switch d.page {
		case fleetOverview:
			a.renderFleetOverview(c, d)
		case fleetMessage:
			a.renderFleetMessage(c, d)
		case fleetAuthorization:
			a.renderFleetReview(c, d)
		case fleetProgress:
			a.renderFleetProgress(c, d)
		case fleetDetails:
			a.renderFleetDetails(c, d)
		case fleetSuggestions:
			a.renderFleetAdvice(c, d)
		case fleetReportPage:
			a.renderFleetReport(c, d)
		}
	})
	if modal.Dismissed() || !d.open {
		a.closeFleet()
	}
}

func (a *App) fleetBack(c *ui.Context, d *fleetDialog) {
	if subtleButton(c, a.tr("返回", "Back"), 6, 12).Clicked() {
		if d.review != nil {
			d.review.cancel()
			d.review = nil
		}
		d.message, d.page, d.err = nil, fleetOverview, ""
		d.detail, d.raw, d.line = ai.FleetResult{}, "", 0
		d.outputLines = nil
		a.touchActivity()
	}
}

func (a *App) renderFleetMessage(c *ui.Context, d *fleetDialog) {
	m := d.message
	target := d.settings.Model + " · " + d.settings.BaseURL
	ui.Text(c, target).FillWidth().SingleLine().TruncateMiddle().Tooltip(target).TextColor(colors(c).TextSecondary)
	ui.TextArea(c.Key(m), &m.body).ReadOnly(true).FillWidth().Grow(1).MinHeight(0).Basis(0).Label(a.tr("发送内容", "Message to send"))
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		if m.request != nil {
			ui.Text(c, a.tr("生成中…", "Generating…")).TextColor(colors(c).TextSecondary)
			ui.Spacer(c)
			if subtleButton(c, a.tr("停止生成", "Stop"), 6, 12).Clicked() {
				a.stopFleet(d)
			}
			return
		}
		a.fleetBack(c, d)
		ui.Spacer(c)
		if glowPrimaryButton(c, a.tr("发送", "Send"), 6, 16).Clicked() {
			a.sendFleetMessage(d, m)
			c.After(time.Millisecond)
		}
	})
}

func (a *App) renderFleetOverview(c *ui.Context, d *fleetDialog) {
	if d.restricted != "" {
		errorBanner(c, d.restricted)
	}
	if len(d.latest) > 0 {
		a.renderFleetResults(c, d)
	} else {
		ui.Text(c, a.trf("目标主机 (%d)", "Selected hosts (%d)", len(d.hosts))).TextColor(colors(c).TextSecondary)
		ui.List(c.Key("fleet-hosts"), &d.list, len(d.targets)).Grow(1).MinHeight(0).Basis(0).FillWidth().Rows(func(row ui.ListRow) {
			target := d.targets[row.Index]
			ctx := row.Context
			ui.Row(ctx).Height(36).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
				a.fleetHostLabel(ctx, d, target.alias)
				label := a.tr("独立连接", "Dedicated connection")
				switch {
				case !supportsBackground(target.host):
					label = a.tr("不可用", "Unavailable")
				case target.live != nil:
					label = a.tr("已连接", "Connected")
				}
				ui.Text(ctx, label).FontSize(12).TextColor(colors(ctx).TextMuted).SingleLine()
			})
		})
	}
	if d.restricted == "" {
		hint := a.tr("排障问题", "Diagnostic question")
		field := ui.TextInput(c.Key("fleet-question"), &d.question).Label(hint).Placeholder(hint).FillWidth().Height(34)
		if len(d.results) == 0 {
			field.AutoFocus()
		}
		if field.Changed() {
			d.err = ""
			a.touchActivity()
		}
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		if d.report != "" && subtleButton(c, a.tr("运维报告", "Report"), 6, 11).Clicked() {
			d.page, d.err = fleetReportPage, ""
		}
		if len(d.advice) > 0 && subtleButton(c, a.tr("查看建议", "Suggestions"), 6, 11).Clicked() {
			d.page, d.err = fleetSuggestions, ""
		}
		if d.script == nil && subtleButton(c, a.tr("同期观察", "Compare over time"), 6, 10).Clicked() {
			a.openFleetObservation(d)
			return
		}
		ui.Spacer(c)
		if d.restricted != "" {
			return
		}
		if len(d.latest) > 0 && subtleButton(c, a.tr("分析结果", "Analyze Results"), 6, 12).Clicked() {
			a.previewFleetMessage(d, true)
			return
		}
		title := a.tr("生成计划", "Create Plan")
		if len(d.plans) > 0 {
			title = a.tr("调整计划", "Revise Plan")
		}
		if applyDisabledButton(glowPrimaryButton(c, title, 6, 12), strings.TrimSpace(d.question) == "").Clicked() {
			a.previewFleetMessage(d, false)
		}
	})
}

func (a *App) fleetHostLabel(c *ui.Context, d *fleetDialog, alias string) {
	h := d.byHost[alias]
	ui.Text(c, alias).Font("monospace").FontSize(12).MinWidth(30).TextColor(colors(c).TextMuted)
	ui.Text(c, h.Name).SingleLine().TruncateMiddle().Grow(1).Shrink(1).Tooltip(formatHostEndpoint(h))
}

func (a *App) fleetStatus(r ai.FleetResult) string {
	text := ai.FleetStatusText(r.Status, a.isEnglish())
	if r.Truncated {
		text += " · " + ai.FleetStatusText("truncated", a.isEnglish())
	}
	if r.AuditError {
		text += a.tr(" · 审计未完成", " · Audit incomplete")
	}
	return text
}

func (a *App) renderFleetResults(c *ui.Context, d *fleetDialog) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		label := a.trf("全部结果 (%d)", "All results (%d)", len(d.latest))
		if len(d.comparisons) > 0 {
			metricName := func(group ai.FleetComparison) string {
				return strings.TrimSpace(ai.FleetCheckName(group.Check, a.isEnglish()) + " " + group.Mount)
			}
			title := label
			if d.metric >= 0 {
				title = metricName(d.comparisons[d.metric])
			}
			ui.PopoverMenuButton(c.Key("select-metric"), title, func(m *ui.Menu) {
				if m.Item(label).Radio(d.metric < 0).Chosen() {
					d.metric = -1
					d.list = ui.ListState{}
				}
				for i, group := range d.comparisons {
					if m.Item(metricName(group)).ID(fmt.Sprintf("metric-%d", i)).Radio(i == d.metric).Chosen() {
						d.metric = i
						d.list = ui.ListState{}
					}
				}
			}).MaxWidth(220).Tooltip(title)
		} else {
			ui.Text(c, label)
		}
		if d.metric >= 0 && len(d.comparisons) > 0 {
			group := d.comparisons[d.metric]
			summary := a.trf("可比 %d/%d", "Comparable %d/%d", group.Valid, group.Total)
			if group.Check != "kernel" {
				summary += a.trf(" · 达到 %d%% 的主机 %d 台", " · Hosts ≥ %d%% · %d", fleetThreshold, group.Above)
			}
			ui.Text(c, summary).FontSize(12).TextColor(colors(c).TextSecondary).SingleLine().Shrink(1)
		} else {
			ui.Text(c, a.trf("成功 %d/%d", "Succeeded %d/%d", d.succeeded, len(d.latest))).FontSize(12).TextColor(colors(c).TextSecondary)
		}
		ui.Spacer(c)
		if d.restricted == "" {
			count := 0
			for _, r := range d.latest {
				if d.include[r.ID] {
					count++
				}
			}
			all := count == len(d.latest)
			if ui.Checkbox(c.Key("include-all"), &all, a.trf("引用 %d/%d", "Include %d/%d", count, len(d.latest))).Changed() {
				for _, r := range d.latest {
					d.include[r.ID] = all
				}
			}
		}
	})
	size := len(d.latest)
	if d.metric >= 0 && len(d.comparisons) > 0 {
		size = len(d.comparisons[d.metric].Rows)
	}
	ui.List(c.Key("fleet-results"), &d.list, size).FillWidth().Grow(1).Basis(0).MinHeight(0).Rows(func(row ui.ListRow) {
		var metric ai.FleetMetric
		var result ai.FleetResult
		if d.metric >= 0 && len(d.comparisons) > 0 {
			metric = d.comparisons[d.metric].Rows[row.Index]
			result = d.byID[metric.ID]
		} else {
			result = d.latest[row.Index]
			metric.Host = result.Host
		}
		a.renderFleetRow(row.Context, d, result, metric)
	})
}

func (a *App) renderFleetRow(c *ui.Context, d *fleetDialog, r ai.FleetResult, m ai.FleetMetric) {
	palette := colors(c)
	ui.Row(c).FillWidth().Height(38).AlignItems(ui.Center).Gap(8).Children(func() {
		if d.restricted == "" {
			include := d.include[r.ID]
			if ui.Checkbox(c.Key("include"), &include, "").Label(a.tr("引用 ", "Include ")+r.ID).Disabled(r.ID == "").Changed() && r.ID != "" {
				d.include[r.ID] = include
			}
		}
		a.fleetHostLabel(c, d, m.Host)
		if m.ID == "" && r.ID != "" {
			ui.Text(c, ai.FleetCheckName(r.Check, a.isEnglish())).FontSize(12).TextColor(palette.TextSecondary)
		}
		label, fg := m.Value, palette.TextPrimary
		switch {
		case r.ID == "":
			label, fg = ai.FleetStatusText("missing", a.isEnglish()), palette.TextMuted
		case r.Status != "success" || r.Truncated || r.AuditError:
			label, fg = a.fleetStatus(r), palette.Warn
		case m.Reason != "":
			label, fg = ai.FleetStatusText(m.Reason, a.isEnglish()), palette.Warn
		case label == "":
			label, fg = a.fleetStatus(r), palette.Success
		case m.Percent >= fleetThreshold:
			fg = palette.Warn
		}
		if r.ID == "" {
			ui.Text(c, label).TextColor(fg)
			return
		}
		ui.Text(c, r.ID).Font("monospace").FontSize(12).TextColor(palette.TextMuted)
		button := ui.ButtonBase(c.Key("metric-value")).Padding(5, 10).MinWidth(72).MaxWidth(240).Cursor(ui.CursorPointer).
			Radius(6).Background(palette.InputBg).Label(a.tr("查看结果 ", "View result ") + r.ID).Tooltip(a.tr("查看原始输出", "View original output"))
		button.Children(func() { ui.Text(c, label).FontSize(13).SingleLine().TruncateMiddle().TextColor(fg) })
		if button.Clicked() {
			a.openFleetDetail(d, r, m.Line)
		}
		if r.Version > 0 && retryableFleetStatus(r.Status) && d.restricted == "" {
			if subtleButton(c, a.tr("重试", "Retry"), 4, 8).Label(a.tr("重试 ", "Retry ") + r.ID).Clicked() {
				a.retryFleetItem(d, r)
			}
		}
	})
}

func (a *App) openFleetDetail(d *fleetDialog, r ai.FleetResult, line int) {
	d.detail, d.line, d.page, d.err = r, line, fleetDetails, ""
	d.raw = ai.VisibleText(r.Output)
	d.outputLines = strings.Split(strings.TrimSuffix(d.raw, "\n"), "\n")
	d.outputList = ui.ListState{}
	d.revealLine = line > 0 && line <= len(d.outputLines)
}

func (a *App) renderFleetDetails(c *ui.Context, d *fleetDialog) {
	r := d.detail
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		a.fleetHostLabel(c, d, r.Host)
		ui.Text(c, r.ID+" · "+ai.FleetCheckName(r.Check, a.isEnglish())+" · "+a.fleetStatus(r)).FontSize(12)
	})
	list := ui.List(c.Key(r.ID), &d.outputList, len(d.outputLines)).FillWidth().Grow(1).Basis(0).MinHeight(0).
		Radius(6).Background(colors(c).InputBg).Label(a.tr("原始输出", "Original output"))
	if d.revealLine {
		d.outputList.ScrollIntoView(d.line - 1)
		d.revealLine = false
	}
	list.Rows(func(row ui.ListRow) {
		ctx := row.Context
		line := ui.Row(ctx).FillWidth().Padding(4, 8).AlignItems(ui.Start).Gap(8)
		if row.Index+1 == d.line {
			line.Background(colors(ctx).Selection)
		}
		line.Children(func() {
			ui.Text(ctx, fmt.Sprintf("%d", row.Index+1)).Font("monospace").FontSize(12).TextColor(colors(ctx).TextMuted).MinWidth(36)
			ui.Text(ctx, d.outputLines[row.Index]).Selectable().Font("monospace").FontSize(13).Grow(1).Shrink(1)
		})
	})
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		a.fleetBack(c, d)
		ui.Spacer(c)
		if r.Attempt > 1 || d.latestID(r) != r.ID {
			ui.PopoverMenuButton(c.Key("attempts"), a.tr("历次结果", "Attempts"), func(m *ui.Menu) {
				for _, other := range d.results {
					if other.Host == r.Host && other.Check == r.Check && m.Item(other.ID+" · "+a.fleetStatus(other)).ID(other.ID).Radio(other.ID == r.ID).Chosen() {
						a.openFleetDetail(d, other, 0)
					}
				}
			})
		}
		if r.Version > 0 {
			ui.Text(c, a.trf("计划 %d · 步骤 %d · 第 %d 次", "Plan %d · Step %d · Attempt %d", r.Version, r.Step, r.Attempt)).FontSize(12)
		}
	})
}
