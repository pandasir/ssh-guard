package desktopui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

func (a *App) observationField(c *ui.Context, label string, v *string, hint string, width float32) {
	ui.Row(c.Key(v)).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).TextColor(colors(c).TextSecondary)
		input := ui.TextInput(c, v).Label(label).Placeholder(hint).MinWidth(0)
		if width == 0 {
			input.Grow(1)
		} else {
			input.Width(width)
		}
		if input.Changed() {
			a.touchActivity()
		}
	})
}

func (a *App) renderObservationForm(c *ui.Context, d *observationView) {
	f := &d.form
	ui.Scroll(c.Key(f)).Grow(1).MinHeight(0).Basis(0).Gap(12).Children(func() {
		if d.template != "" {
			ui.Text(c, d.template).FillWidth().TextColor(colors(c).TextPrimary)
		}
		if validRelease(d.record) {
			label := a.tr("使用已确认的发布时间", "Use confirmed release") + " · " + d.record.FinishedAt.Local().Format("01-02 15:04:05")
			if ui.Checkbox(c, &d.useRelease, label).Changed() {
				f.manual = false
			}
		}
		if !d.useRelease {
			ui.RadioGroup(c, func() {
				ui.Radio(c, &f.manual, false, a.tr("立即开始", "Start now"))
				ui.Radio(c, &f.manual, true, a.tr("等待发布", "Wait for release"))
			}).Row().Gap(14)
		}
		ui.Row(c).Gap(14).Wrap().Children(func() {
			a.observationField(c, a.tr("时长（分）", "Minutes"), &f.minutes, "10", 52)
			a.observationField(c, a.tr("间隔（秒）", "Interval (s)"), &f.seconds, "30", 60)
			if f.manual {
				a.observationField(c, a.tr("最多等待（分）", "Wait up to (min)"), &f.waiting, "5", 52)
			}
			a.observationField(c, a.tr("总量（MiB）", "Total (MiB)"), &f.budget, "8", 50)
		})
		ui.Row(c).Gap(14).Wrap().Children(func() {
			ui.Checkbox(c, &f.resources, a.tr("CPU 与内存", "CPU and memory"))
			ui.Checkbox(c, &f.service, a.tr("服务状态与版本", "Service and version"))
			ui.Checkbox(c, &f.config, a.tr("Nginx 上游端口", "Nginx upstream port"))
			ui.Checkbox(c, &f.http, a.tr("HTTP 错误率", "HTTP error rate"))
		})
		if f.http || f.service || f.config {
			a.observationField(c, a.tr("服务", "Service"), &f.scope.Service, "api-b", 0)
		}
		if f.config {
			a.observationField(c, a.tr("配置文件", "Config file"), &f.scope.ConfigPath, "/etc/nginx/nginx.conf", 0)
		}
		if f.http {
			a.observationField(c, a.tr("访问日志", "Access log"), &f.scope.LogPath, "/var/log/nginx/access.log", 0)
			ui.Row(c).Gap(14).Wrap().Children(func() {
				a.observationField(c, a.tr("业务路由", "Route"), &f.scope.Route, "/api/orders", 225)
				a.observationField(c, a.tr("端口", "Port"), &f.port, a.tr("可选", "Optional"), 92)
			})
			ui.Checkbox(c, &f.finalRead, a.tr("窗口结束时读取最后一段日志（最多 10 秒）", "Read the last log interval at the end (up to 10 s)"))
		}
		ui.Row(c).AlignItems(ui.Center).Gap(14).Children(func() {
			ui.Text(c, a.tr("提醒", "Notify")).Bold().TextColor(colors(c).TextPrimary)
			ui.RadioGroup(c, func() {
				ui.Radio(c, &f.notifyEnd, false, a.tr("仅异常", "Incidents only"))
				ui.Radio(c, &f.notifyEnd, true, a.tr("异常及结束", "Incidents and completion"))
			}).Row().Gap(14)
		})
		ui.Row(c).Wrap().Gap(12).Children(func() {
			if f.resources {
				a.observationField(c, "CPU ≥ %", &f.cpu, "90", 50)
				a.observationField(c, a.tr("内存 ≥ %", "Memory ≥ %"), &f.memory, "90", 50)
			}
			if f.http {
				a.observationField(c, "5xx ≥ %", &f.rate, "5", 50)
				a.observationField(c, a.tr("最少请求", "Min requests"), &f.minimum, "10", 66)
			}
		})
		if f.resources || f.http || f.service {
			ui.Row(c).Gap(14).Wrap().Children(func() {
				a.observationField(c, a.tr("连续异常次数", "Consecutive breaches"), &f.consecutive, "2", 50)
				a.observationField(c, a.tr("连续恢复次数", "Consecutive recoveries"), &f.recovery, "2", 50)
			})
		}
	})
	ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
		if subtleButton(c, a.tr("取消", "Cancel"), 5, 10).Clicked() {
			d.open = false
			return
		}
		if glowPrimaryButton(c, a.tr("预览计划", "Review plan"), 5, 12).Clicked() {
			a.previewObservation(d)
		}
	})
}

func (a *App) renderObservationReview(c *ui.Context, d *observationView) {
	p := d.review
	f := p.form
	palette := colors(c)
	ui.Scroll(c.Key(p)).Grow(1).MinHeight(0).Basis(0).Gap(10).Children(func() {
		for _, target := range d.sources.targets {
			transport := a.tr("独立连接", "Dedicated connection")
			if target.live != nil {
				transport = a.tr("当前连接", "Current connection")
			}
			ui.Text(c, target.alias+" · "+formatHostEndpoint(target.host)+" · "+transport).FillWidth().TextColor(palette.TextPrimary)
		}
		title := a.tr("批准后立即开始", "Start on approval")
		if f.manual {
			title = a.trf("等待发布最多 %s 分钟，标记后观察 %s 分钟", "Wait up to %s min, then observe for %s min", f.waiting, f.minutes)
		} else if !p.release.IsZero() {
			title = a.tr("已确认发布", "Confirmed release")
		}
		ui.Text(c, title+" · "+p.windowLabel(a, time.Now())).FillWidth().Bold().TextColor(palette.TextPrimary)
		ui.Text(c, a.trf("每 %s 秒 · 最多 %d 次读取 · 每项最多 10 秒、64 KiB · 共 %s", "Every %s s · Up to %d reads · 10 s and 64 KiB per check · %s total", f.seconds, p.count, formatByteSize(int64(p.bytes)))).FillWidth().TextColor(palette.TextPrimary)
		for _, check := range p.checks {
			ui.Column(c.Key(check.Name)).Gap(5).FillWidth().Children(func() {
				ui.Text(c, observationCheckTitle(a, check.Name)).TextColor(palette.TextPrimary).Bold()
				operation := check.Operation
				height := float32(62)
				if strings.Contains(operation, "\n") {
					height = 90
				}
				ui.Scroll(c.Key(check.Name)).FillWidth().Height(height).Padding(8).Radius(6).Background(palette.InputBg).Children(func() {
					ui.Text(c, operation).Font("monospace").FillWidth().TextColor(palette.TextPrimary)
				})
			})
		}
		var alerts []string
		if f.resources {
			alerts = append(alerts, fmt.Sprintf("CPU ≥ %s%%", f.cpu), a.tr("内存", "Memory")+" ≥ "+f.memory+"%")
		}
		if f.service {
			alerts = append(alerts, a.tr("服务未运行", "Service inactive"))
		}
		if f.http {
			alerts = append(alerts, a.trf("5xx ≥ %s%%，最少 %s 次请求", "5xx ≥ %s%% with at least %s requests", f.rate, f.minimum))
		}
		if len(alerts) > 0 {
			ui.Text(c, strings.Join(alerts, " · ")).FillWidth().TextColor(palette.TextPrimary)
			note := a.trf("连续 %s 次异常提醒，连续 %s 次正常恢复", "Alert after %s breaches, recover after %s healthy samples", f.consecutive, f.recovery)
			if f.notifyEnd {
				note += a.tr(" · 结束时提醒", " · Notify on completion")
			} else {
				note += a.tr(" · 仅异常", " · Incidents only")
			}
			ui.Text(c, note).FillWidth().TextColor(palette.TextPrimary)
		}
	})
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, a.tr("计划有效至 ", "Review by ")+p.expires.Local().Format("15:04:05")).TextColor(palette.TextSecondary)
		ui.Spacer(c)
		if subtleButton(c, a.tr("返回修改", "Edit"), 5, 10).Clicked() {
			d.review = nil
			return
		}
		if glowPrimaryButton(c, a.tr("授权观察", "Approve observation"), 5, 12).Clicked() {
			a.approveObservation(d)
		}
	})
}
