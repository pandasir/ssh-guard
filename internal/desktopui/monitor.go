package desktopui

import (
	"context"
	"fmt"
	"time"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
)

type monitorPanel struct {
	pane   *SessionTab
	cancel context.CancelFunc
	sample sshproxy.ServerStats
	err    error
}

func canMonitor(pane *SessionTab) bool {
	if pane == nil || pane.conn == nil || pane.status != "connected" || pane.closing || pane.kind != tabKindSSH {
		return false
	}
	live := pane.conn.liveSession()
	return live != nil && !live.IsPTYJump()
}

func (a *App) monitorLabel() string {
	if a.monitor != nil {
		return a.tr("关闭资源监控", "Close Resource Monitor")
	}
	return a.tr("资源监控", "Resource Monitor")
}

func (a *App) stopPaneMonitor(pane *SessionTab) {
	if a.monitor != nil && a.monitor.pane == pane {
		a.stopMonitor()
	}
}

func (a *App) stopMonitor() {
	if a.monitor != nil {
		a.monitor.cancel()
		a.monitor = nil
	}
}

func (a *App) toggleMonitor(pane *SessionTab) {
	if !a.unlocked || pane != a.activeSessionTab() || a.hasOtherBlockingModal(pane) {
		return
	}
	a.touchActivity()
	if a.monitor != nil {
		a.stopMonitor()
		return
	}
	if !canMonitor(pane) {
		return
	}
	live := pane.conn.liveSession()
	if live == nil {
		return
	}
	a.fileFocus = false
	a.leaveFilePane(pane.remoteFiles)
	if pane.remoteFiles != nil {
		pane.remoteFiles.editingPath = false
	}
	ctx, cancel := context.WithCancel(context.Background())
	panel := &monitorPanel{pane: pane, cancel: cancel}
	a.monitor = panel
	epoch := a.unlockEpoch.Load()
	go func() {
		defer cancel()
		var prev sshproxy.ServerStats
		for {
			readCtx, stop := context.WithTimeout(ctx, 8*time.Second)
			sample, err := live.SampleServer(readCtx, prev)
			stop()
			if ctx.Err() != nil {
				return
			}
			a.runUIEpoch(epoch, func() {
				if a.monitor != panel || a.activeSessionTab() != pane || pane.conn.liveSession() != live {
					return
				}
				panel.sample, panel.err = sample, err
			})
			if err != nil {
				return
			}
			prev = sample
			select {
			case <-ctx.Done():
				return
			case <-live.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
}

func metricRow(c *ui.Context, label, value string) {
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(colTextSecondary).SingleLine().Grow(1).TruncateMiddle().Tooltip(label)
		ui.Text(c, value).FontSize(12).TextColor(colTextPrimary).SingleLine()
	})
}

func usageBar(c *ui.Context, ratio float64) {
	color := colAccentLight
	if ratio >= 0.9 {
		color = colWarn
	}
	ui.Box(c).Height(4).FillWidth().Background(colSurfaceBtn).Radius(2).DrawOver(func(p *ui.Painter, r ui.Rect) {
		r.W *= float32(min(1, max(0, ratio)))
		if r.W > 0 {
			p.Fill(r, color, 2)
		}
	})
}

func capacityBar(c *ui.Context, label string, used, total int64) {
	if total <= 0 {
		return
	}
	ratio := float64(used) / float64(total)
	metricRow(c, label, fmt.Sprintf("%s / %s   %.0f%%", formatByteSize(used), formatByteSize(total), 100*ratio))
	usageBar(c, ratio)
}

func (a *App) renderMonitor(c *ui.Context) {
	panel := a.monitor
	ui.Column(c.Key(panel)).Fill().Background(colSidebarBg).BorderWidth(0, 0, 0, 1).BorderColor(colBorderStrong).Children(func() {
		ui.Row(c).Padding(7, 10).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(colDivider).Children(func() {
			ui.Text(c, a.tr("资源监控", "Resource Monitor")).FontSize(13).FontWeight(600).Grow(1)
			iconToolButton(c, iconCloseSVG, a.monitorLabel(), false).OnClick(a.stopMonitor)
		})
		if panel.err != nil {
			ui.Column(c).Center().Fill().Gap(10).Padding(12).Children(func() {
				ui.Text(c, a.tr("无法读取 Linux 资源数据", "Linux metrics unavailable")).TextColor(colWarn).Tooltip(panel.err.Error())
				subtleButton(c, a.tr("重试", "Retry"), 5, 10).OnClick(func() {
					a.stopMonitor()
					a.toggleMonitor(panel.pane)
				})
			})
			return
		}
		s := panel.sample
		if s.Time.IsZero() {
			ui.Text(c, a.tr("正在读取…", "Loading…")).Padding(12).TextColor(colTextMuted)
			return
		}
		ui.Scroll(c.Key("monitor-values")).Grow(1).Padding(14).Gap(9).Children(func() {
			cpu, network := "—", "—"
			if s.CPU >= 0 {
				cpu = fmt.Sprintf("%.1f%%", s.CPU)
			}
			if s.ReceivedPerSecond >= 0 {
				network = fmt.Sprintf("↓ %s/s    ↑ %s/s", formatByteSize(s.ReceivedPerSecond), formatByteSize(s.SentPerSecond))
			}
			metricRow(c, "CPU", cpu)
			usageBar(c, s.CPU/100)
			metricRow(c, a.tr("平均负载", "Load average"), fmt.Sprintf("%.2f   %.2f   %.2f", s.Load[0], s.Load[1], s.Load[2]))
			metricRow(c, a.tr("运行时间", "Uptime"), s.Uptime.Truncate(time.Second).String())
			capacityBar(c, a.tr("内存", "Memory"), s.MemoryUsed, s.MemoryTotal)
			capacityBar(c, "Swap", s.SwapUsed, s.SwapTotal)
			metricRow(c, a.tr("网络", "Network"), network)
			if len(s.Disks) > 0 {
				ui.Text(c, a.tr("磁盘", "Disks")).FontSize(13).FontWeight(600).Padding(6, 0)
				for _, disk := range s.Disks {
					capacityBar(c, disk.Mount, disk.Used, disk.Total)
				}
			}
			if len(s.Processes) > 0 {
				ui.Row(c).Padding(6, 0).AlignItems(ui.Center).Children(func() {
					ui.Text(c, a.tr("进程", "Processes")).FontSize(13).FontWeight(600).Grow(1)
					ui.Text(c, "CPU").FontSize(12).Width(62).TextColor(colTextMuted)
					ui.Text(c, "RSS").FontSize(12).Width(80).TextColor(colTextMuted)
				})
				for _, process := range s.Processes {
					ui.Row(c.Key(process.PID)).AlignItems(ui.Center).Children(func() {
						ui.Text(c, process.Name).Grow(1).SingleLine().TruncateMiddle().FontSize(12).Tooltip(fmt.Sprintf("%s · PID %d", process.Name, process.PID))
						ui.Text(c, fmt.Sprintf("%.1f%%", process.CPU)).FontSize(12).Width(62)
						ui.Text(c, formatByteSize(process.Memory)).FontSize(12).Width(80)
					})
				}
			}
		})
	})
}
