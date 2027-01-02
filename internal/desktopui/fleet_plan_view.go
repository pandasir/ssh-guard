package desktopui

import (
	"fmt"
	"strings"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
)

func (a *App) renderFleetReview(c *ui.Context, d *fleetDialog) {
	r := d.review
	if r.run == nil {
		ui.Text(c, a.tr("正在核对主机与守卫规则…", "Checking hosts and guard rules…"))
		ui.Spacer(c)
		if subtleButton(c, a.tr("停止", "Stop"), 6, 12).Clicked() {
			a.stopFleet(d)
		}
		return
	}
	run := r.run
	remaining := time.Until(run.expires)
	expired := remaining <= 0
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		label := a.trf("计划 %d", "Plan %d", d.version)
		if r.retryID != "" {
			label = a.trf("重试 %s · 计划 %d", "Retry %s · Plan %d", r.retryID, d.version)
		}
		ui.Text(c, label).Bold().Grow(1)
		if expired {
			ui.Text(c, a.tr("授权预览已过期", "Preview expired")).TextColor(colors(c).Warn)
		} else {
			ui.Text(c, a.trf("剩余 %d 秒", "%d s remaining", int(remaining.Seconds())+1)).TextColor(colors(c).TextSecondary)
		}
	})
	ui.Scroll(c.Key(r)).Grow(1).Basis(0).MinHeight(0).Gap(8).Children(func() {
		for _, change := range r.changes {
			ui.Text(c, change).FontSize(12).TextColor(colors(c).Warn)
		}
		for i, item := range run.items {
			if i == 0 || run.items[i-1].result.Step != item.result.Step {
				a.renderFleetStep(c.Key(item.result.Step), item)
			}
			a.renderFleetApproval(c.Key(item.result.ID), d, item, expired)
		}
	})
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		a.fleetBack(c, d)
		ui.Spacer(c)
		if expired {
			if subtleButton(c, a.tr("重新预览", "Refresh Preview"), 6, 12).Clicked() {
				a.reviewFleetPlan(d, r.plan, r.retryID)
			}
			return
		}
		count, ready := fleetSelection(run)
		title := a.trf("授权并检查 (%d)", "Authorize & Run (%d)", count)
		if count == 0 && ready {
			title = a.tr("记录预检结果", "Record Preflight Results")
		}
		if applyDisabledButton(glowPrimaryButton(c, title, 6, 14), !ready).Clicked() && ready {
			a.authorizeFleet(d, r)
			c.After(time.Millisecond)
		}
	})
}

func (a *App) renderFleetStep(c *ui.Context, item *fleetRunItem) {
	step := item.step
	palette := colors(c)
	ui.Column(c).FillWidth().Padding(10, 12).Gap(6).Radius(7).Background(palette.InputBg).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			title := a.trf("步骤 %d · %s", "Step %d · %s", item.result.Step, ai.FleetCheckName(step.Check, a.isEnglish()))
			ui.Text(c, title).Bold().SingleLine().Grow(1)
			ui.Text(c, a.fleetCondition(step)).FontSize(12).TextColor(palette.TextSecondary).SingleLine()
		})
		ui.Text(c, step.Purpose).FontSize(13).SingleLine().TruncateMiddle().Tooltip(step.Purpose)
		ui.Text(c, sshproxy.DiagnosticCommand(step.Check)).Font("monospace").FontSize(13).TextColor(palette.Success)
		if step.After > 0 {
			ui.Text(c, a.tr("前置检查失败、条件未满足或证据缺失时跳过。", "Skipped on failure, unmet conditions or missing evidence.")).TextColor(palette.TextSecondary).FontSize(12)
		}
	})
}

func (a *App) renderFleetApproval(c *ui.Context, d *fleetDialog, item *fleetRunItem, expired bool) {
	r := item.result
	host := d.byHost[r.Host]
	ui.Row(c).AlignItems(ui.Center).Gap(8).Padding(0, 8).Children(func() {
		disabled := expired || r.Status != ""
		checkbox := ui.Checkbox(c.Key("allow"), &item.authorized, "").Disabled(disabled).Label(a.tr("授权 ", "Authorize ") + r.ID)
		if checkbox.Changed() {
			item.confirmed = false
			a.touchActivity()
		}
		a.fleetHostLabel(c, d, r.Host)
		ui.Text(c, formatHostEndpoint(host)).TextColor(colors(c).TextSecondary).SingleLine().TruncateMiddle().Shrink(1).FontSize(12)
		if r.Status != "" {
			ui.Text(c, a.fleetStatus(r)).TextColor(colors(c).Warn).FontSize(12)
		}
		if item.confirmation != "" {
			label := a.tr("守卫单次放行", "Approve guard once")
			ui.Text(c, item.confirmation).FontSize(12).TextColor(colors(c).Warn).MaxWidth(140).SingleLine().TruncateMiddle().Tooltip(item.confirmation)
			ui.Checkbox(c.Key("guard"), &item.confirmed, label).Label(label + " " + r.ID).Disabled(disabled || !item.authorized).Tooltip(item.confirmation)
		}
	})
}

func (a *App) renderFleetProgress(c *ui.Context, d *fleetDialog) {
	p := d.running
	total := len(d.results) - p.first
	ui.Text(c, a.trf("已完成 %d/%d", "Completed %d/%d", total-len(p.slots), total)).Bold()
	ui.Scroll(c.Key(p)).MinHeight(0).Basis(0).Grow(1).Gap(6).Children(func() {
		for _, r := range d.results[p.first:] {
			ui.Row(c.Key(r.ID)).AlignItems(ui.Center).Gap(8).Height(28).Children(func() {
				a.fleetHostLabel(c, d, r.Host)
				ui.Text(c, ai.FleetCheckName(r.Check, a.isEnglish())).FontSize(12)
				status := a.fleetStatus(r)
				if _, pending := p.slots[r.ID]; pending {
					status = a.tr("等待结果…", "Awaiting result…")
				}
				ui.Text(c, status).FontSize(12).MinWidth(120).TextColor(colors(c).TextSecondary)
			})
		}
	})
	ui.Row(c).Justify(ui.End).Children(func() {
		if applyDisabledButton(subtleButton(c, a.tr("停止检查", "Stop Checks"), 6, 12), d.stopped).Clicked() {
			a.stopFleet(d)
		}
	})
}

func (a *App) renderFleetAdvice(c *ui.Context, d *fleetDialog) {
	palette := colors(c)
	ui.Scroll(c.Key("fleet-advice")).MinHeight(0).Basis(0).Grow(1).Gap(12).Children(func() {
		for i, advice := range d.advice {
			ui.Column(c.Key(i)).FillWidth().Gap(8).Children(func() {
				label := a.tr("引用无法核实", "Unverified reference")
				if advice.Linked {
					label = fmt.Sprintf("%s · %s", advice.Host, advice.ID)
				}
				ui.Text(c, label).Bold().TextColor(palette.TextPrimary)
				fields := []struct{ title, value string }{
					{a.tr("推断", "Hypothesis"), advice.Analysis},
					{a.tr("建议变更", "Change"), advice.Change},
					{a.tr("影响", "Impact"), advice.Impact},
					{a.tr("前提", "Prerequisites"), advice.Prerequisite},
					{a.tr("验证方法", "Verification"), advice.Verify},
					{a.tr("回滚条件", "Rollback trigger"), advice.RollbackWhen},
					{a.tr("恢复步骤", "Recovery"), advice.Rollback},
				}
				var missing []string
				for _, field := range fields {
					if field.value == "" {
						missing = append(missing, field.title)
						continue
					}
					ui.Row(c).Gap(8).Children(func() {
						ui.Text(c, field.title).Width(120).TextColor(palette.TextSecondary)
						ui.Text(c, field.value).Grow(1).Shrink(1)
					})
				}
				if advice.Change != "" || advice.Rollback != "" {
					missing = append(missing, a.tr("原配置和可用备份", "Original configuration and backup availability"))
				}
				if len(missing) > 0 {
					ui.Text(c, a.tr("待核实 · ", "Unverified · ")+strings.Join(missing, a.tr("、", ", "))).TextColor(palette.Warn)
				}
			})
		}
	})
	ui.Row(c).Children(func() { a.fleetBack(c, d) })
}
