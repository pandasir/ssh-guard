package desktopui

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
)

const monitorInterval = 2 * time.Second

var (
	iconMonitorPause  = workspaceIcon(`<path d="M8 5v14M16 5v14" stroke-width="3"/>`)
	iconMonitorResume = workspaceIcon(`<path d="M7 4l12 8-12 8z"/>`)
)

type monitorPanel struct {
	pane       *SessionTab
	live       *sshproxy.LiveSession
	cancel     context.CancelFunc
	paused     atomic.Bool
	generation atomic.Uint64
	alerts     [2]monitorAlert
	sample     sshproxy.ServerStats
	history    []monitorPoint
	err        error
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

// Switching tools keeps the same terminal mounted, so its initial AutoFocus
// will not run again. Background cleanup must not take focus from another view.
func (a *App) dismissMonitor() {
	a.stopMonitor()
	if pane := a.activeSessionTab(); pane != nil {
		a.terminalFocus = pane.term
	}
}

func (a *App) toggleMonitor(pane *SessionTab) {
	if !a.unlocked || pane != a.activeSessionTab() || a.hasOtherBlockingModal(pane) {
		return
	}
	a.touchActivity()
	if a.monitor != nil {
		a.dismissMonitor()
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
	a.fileWorkspace = false
	a.leaveFilePane(pane.remoteFiles)
	if pane.remoteFiles != nil {
		pane.remoteFiles.editingPath = false
	}
	ctx, cancel := context.WithCancel(context.Background())
	panel := &monitorPanel{pane: pane, live: live, cancel: cancel}
	a.monitor = panel
	a.terminalFocus = pane.term
	epoch := a.unlockEpoch.Load()
	hostID := pane.host.ID
	go func() {
		defer cancel()
		var prev sshproxy.ServerStats
		var previousGeneration uint64
		var delay time.Duration
		for {
			select {
			case <-ctx.Done():
				return
			case <-live.Done():
				return
			case <-time.After(delay):
			}
			delay = monitorInterval
			generation := panel.generation.Load()
			if previousGeneration != generation {
				previousGeneration = generation
				// Do not average CPU or throughput over a gap in collection.
				prev = sshproxy.ServerStats{}
			}
			if panel.paused.Load() {
				continue
			}
			readCtx, stop := context.WithTimeout(ctx, 8*time.Second)
			release, err := a.acquireSample(readCtx, hostID)
			if err != nil {
				stop()
				if ctx.Err() != nil {
					return
				}
				prev = sshproxy.ServerStats{}
				a.runUIEpoch(epoch, func() {
					if a.monitor == panel {
						panel.alerts = [2]monitorAlert{}
					}
				})
				continue
			}
			if panel.paused.Load() || generation != panel.generation.Load() {
				release()
				stop()
				continue
			}
			if time.Since(prev.Time) > 2*monitorInterval {
				prev = sshproxy.ServerStats{}
			}
			sample, err := live.SampleServer(readCtx, prev)
			release()
			stop()
			if ctx.Err() != nil {
				return
			}
			a.runUIEpoch(epoch, func() {
				if a.monitor != panel || a.activeSessionTab() != pane || pane.conn == nil || pane.conn.liveSession() != live || panel.generation.Load() != generation {
					return
				}
				panel.err = err
				if err != nil {
					panel.alerts = [2]monitorAlert{}
				} else if !panel.paused.Load() {
					panel.record(sample)
				}
			})
			if panel.generation.Load() != generation {
				continue
			}
			if err != nil {
				return
			}
			prev = sample
		}
	}()
}

func metricRow(c *ui.Context, label, value string) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(colors(c).TextSecondary).SingleLine().Grow(1).TruncateMiddle().Tooltip(label)
		ui.Text(c, value).Font("monospace").FontSize(12).TextColor(colors(c).TextPrimary).SingleLine()
	})
}

func capacityBar(c *ui.Context, label string, used, total int64) {
	palette := colors(c)
	if total <= 0 {
		return
	}
	ratio := float64(used) / float64(total)
	color := palette.AccentText
	if ratio >= 0.9 {
		color = palette.Warn
	}
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		metricRow(c, label, fmt.Sprintf("%s / %s   %.0f%%", formatByteSize(used), formatByteSize(total), 100*ratio))
		ui.Box(c).Height(7).FillWidth().DrawOver(func(p *ui.Painter, r ui.Rect) {
			count := max(1, int(r.W/7))
			step := (r.W + 2) / float32(count)
			filled := int(ratio*float64(count) + .5)
			for i := range count {
				tint := palette.SurfaceBtn
				if i < filled {
					tint = color
				}
				p.Fill(ui.Rect{X: r.X + float32(i)*step, Y: r.Y, W: step - 2, H: r.H}, tint, 1)
			}
		})
	})
}

func (a *App) renderMonitor(c *ui.Context) {
	palette := colors(c)
	panel := a.monitor
	s := panel.sample
	ui.Column(c.Key(panel)).Fill().Background(palette.SidebarBg).BorderWidth(0, 0, 0, 1).BorderColor(palette.Divider).Children(func() {
		ui.Row(c).Padding(7, 10, 7, 16).Gap(4).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(palette.Divider).Children(func() {
			ui.Text(c, a.tr("资源监控", "Resource Monitor")).FontSize(13).FontWeight(600).TextColor(palette.TextPrimary).Grow(1)
			if panel.err == nil && !s.Time.IsZero() {
				paused := panel.paused.Load()
				icon, label := iconMonitorPause, a.tr("暂停采样", "Pause sampling")
				if paused {
					icon, label = iconMonitorResume, a.tr("恢复采样", "Resume sampling")
				}
				iconToolButton(c.Key("monitor-pause"), icon, label, paused).OnClick(func() {
					a.touchActivity()
					panel.paused.Store(!paused)
					panel.generation.Add(1)
					panel.alerts = [2]monitorAlert{}
				})
			}
			iconToolButton(c.Key("monitor-close"), iconCloseSVG, a.monitorLabel(), false).OnClick(a.dismissMonitor)
		})
		if panel.err != nil {
			ui.Column(c).Center().Fill().Gap(10).Padding(12).Children(func() {
				ui.Text(c, a.tr("无法读取 Linux 资源数据", "Linux metrics unavailable")).TextColor(palette.Warn).Tooltip(panel.err.Error())
				subtleButton(c, a.tr("重试", "Retry"), 5, 10).OnClick(func() {
					a.stopMonitor()
					a.toggleMonitor(panel.pane)
				})
			})
			return
		}
		if s.Time.IsZero() {
			ui.Text(c, a.tr("正在读取…", "Loading…")).Padding(12).TextColor(palette.TextMuted)
			return
		}
		ui.Scroll(c.Key("monitor-values")).Grow(1).Padding(0, 16).Children(func() {
			ui.Column(c).FillWidth().Gap(7).Padding(14, 0).BorderWidth(0, 0, 1, 0).BorderColor(palette.Divider).Children(func() {
				cpu := "—"
				if s.CPU >= 0 {
					cpu = fmt.Sprintf("%.1f%%", s.CPU)
				}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					ui.Text(c, "CPU").FontSize(13).FontWeight(600).TextColor(palette.TextPrimary).Grow(1)
					a.renderMonitorAlert(c, panel, alertCPU)
					ui.Text(c, cpu).Font("monospace").FontSize(16).FontWeight(600).TextColor(palette.AccentText)
				})
				monitorChart(c, panel.history, false)
				metricRow(c, a.tr("平均负载", "Load average"), fmt.Sprintf("%.2f   %.2f   %.2f", s.Load[0], s.Load[1], s.Load[2]))
				metricRow(c, a.tr("运行时间", "Uptime"), s.Uptime.Truncate(time.Second).String())
			})
			ui.Column(c).FillWidth().Gap(11).Padding(14, 0).BorderWidth(0, 0, 1, 0).BorderColor(palette.Divider).Children(func() {
				ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Grow(1).MinWidth(0).Children(func() {
						capacityBar(c, a.tr("内存", "Memory"), s.MemoryUsed, s.MemoryTotal)
					})
					a.renderMonitorAlert(c, panel, alertMemory)
				})
				capacityBar(c, "Swap", s.SwapUsed, s.SwapTotal)
				if len(s.Disks) > 0 {
					ui.Text(c, a.tr("磁盘", "Disks")).FontSize(13).FontWeight(600).TextColor(palette.TextPrimary)
					for _, disk := range s.Disks {
						capacityBar(c, disk.Mount, disk.Used, disk.Total)
					}
				}
			})
			ui.Column(c).FillWidth().Gap(8).Padding(14, 0).BorderWidth(0, 0, 1, 0).BorderColor(palette.Divider).Children(func() {
				ui.Text(c, a.tr("网络", "Network")).FontSize(13).FontWeight(600).TextColor(palette.TextPrimary)
				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).Children(func() {
					ui.Text(c, "↓ "+monitorRate(s.ReceivedPerSecond)).Font("monospace").FontSize(12).TextColor(palette.Success).Tooltip(a.tr("接收", "Received"))
					ui.Text(c, "↑ "+monitorRate(s.SentPerSecond)).Font("monospace").FontSize(12).TextColor(palette.AccentText).Tooltip(a.tr("发送", "Sent"))
				})
				monitorChart(c, panel.history, true)
			})
			if len(s.Processes) > 0 {
				a.renderMonitorProcesses(c, s.Processes)
			}
		})
	})
}

func monitorRate(bytes int64) string {
	if bytes < 0 {
		return "—"
	}
	return formatByteSize(bytes) + "/s"
}

func (a *App) renderMonitorProcesses(c *ui.Context, processes []sshproxy.ProcessUsage) {
	palette := colors(c)
	ui.Column(c).FillWidth().Padding(14, 0).Gap(9).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, a.tr("进程", "Processes")).FontSize(13).FontWeight(600).TextColor(palette.TextPrimary).Grow(1)
			ui.Text(c, "CPU").FontSize(12).Width(62).TextAlign(ui.End).TextColor(palette.TextMuted)
			ui.Text(c, "RSS").FontSize(12).Width(82).TextAlign(ui.End).TextColor(palette.TextMuted).Tooltip(a.tr("常驻内存", "Resident memory"))
		})
		for _, process := range processes {
			ui.Row(c.Key(process.PID)).FillWidth().AlignItems(ui.Center).Font("monospace").FontSize(12).TextColor(palette.TextSecondary).Children(func() {
				ui.Text(c, process.Name).Grow(1).SingleLine().TruncateMiddle().Tooltip(fmt.Sprintf("%s · PID %d", process.Name, process.PID))
				ui.Text(c, fmt.Sprintf("%.1f%%", process.CPU)).Width(62).TextAlign(ui.End).SingleLine()
				ui.Text(c, formatByteSize(process.Memory)).Width(82).TextAlign(ui.End).SingleLine()
			})
		}
	})
}
