package desktopui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime/debug"
	"sync"
	"time"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

const (
	replayMaxEventGap = 1500 * time.Millisecond
	replayUIInterval  = 200 * time.Millisecond
)

// blockedReplayConn satisfies terminal.Options.Conn for read-only .cast replay.
// Read blocks until Close; Write discards input; Resize is a no-op so
// ResizeByConn=true locks the terminal to the recording header's width/height.
type blockedReplayConn struct {
	closed chan struct{}
	once   sync.Once
}

func newBlockedReplayConn() *blockedReplayConn {
	return &blockedReplayConn{closed: make(chan struct{})}
}

func (c *blockedReplayConn) Read([]byte) (int, error) {
	<-c.closed
	return 0, io.EOF
}
func (c *blockedReplayConn) Write(p []byte) (int, error) { return len(p), nil }
func (c *blockedReplayConn) Resize(int, int) error       { return nil }
func (c *blockedReplayConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

type replayController struct {
	recording store.Recording
	recID     string
	hostName  string
	width     int
	height    int

	reader *sshproxy.CastReader
	term   *terminal.Terminal
	cancel context.CancelFunc
	done   <-chan struct{}

	mu       sync.Mutex
	paused   bool
	speed    float64
	speedStr string
	progress float64
	finished bool
	err      error
	changed  chan struct{}
}

func computeReplayDelay(eventTime, elapsed, speed float64) time.Duration {
	if speed <= 0 {
		speed = 1
	}
	delta := (eventTime - elapsed) / speed
	if delta <= 0 {
		return 0
	}
	if delta >= replayMaxEventGap.Seconds() {
		return replayMaxEventGap
	}
	return time.Duration(delta * float64(time.Second))
}

func parseSpeedLabel(label string) float64 {
	switch label {
	case "1x":
		return 1
	case "4x":
		return 4
	default:
		return 2
	}
}

func (rc *replayController) togglePaused() {
	rc.mu.Lock()
	rc.paused = !rc.paused
	close(rc.changed)
	rc.changed = make(chan struct{})
	rc.mu.Unlock()
}

func (rc *replayController) setSpeedLabel(label string) {
	rc.mu.Lock()
	rc.speedStr = label
	rc.speed = parseSpeedLabel(label)
	close(rc.changed)
	rc.changed = make(chan struct{})
	rc.mu.Unlock()
}

func (rc *replayController) snapshot() (paused bool, speedStr string, progress float64, finished bool, err error) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return rc.paused, rc.speedStr, rc.progress, rc.finished, rc.err
}

func (rc *replayController) close() {
	if rc == nil {
		return
	}
	if rc.cancel != nil {
		rc.cancel()
	}
	if rc.done != nil {
		<-rc.done
	}
	if rc.reader != nil {
		_ = rc.reader.Close()
	}
	if rc.term != nil {
		_ = rc.term.Close()
		rc.term = nil
	}
}

func (a *App) openAuditModal() {
	if !a.unlocked || a.hasSecurityPromptOpen(a.activeSessionTab()) {
		return
	}
	a.closeSiblingModals()
	a.auditSearch = auditSearchState{}
	if !a.loadAuditPage(nil) {
		return
	}
	a.auditOpen = true
}

func (a *App) openRecordingsModal() {
	if !a.unlocked || a.hasSecurityPromptOpen(a.activeSessionTab()) {
		return
	}
	a.closeSiblingModals()
	recs, err := a.store.ListRecordings(100)
	if err != nil {
		a.pushToast(a.tr("读取录像列表失败", "Failed to Load Recordings"), err.Error(), "error")
		return
	}
	a.recordings = recs
	a.recordingsOpen = true
}

func (a *App) startReplay(rec store.Recording) {
	a.touchActivity()
	a.stopReplay()
	a.recordingsOpen = false

	cr, err := sshproxy.OpenRecordingReader(rec, a.vault)
	if err != nil {
		a.pushToast(a.tr("打开录像失败", "Failed to Open Recording"), err.Error(), "error")
		return
	}
	if err := a.ensureTerminalRuntime(); err != nil {
		_ = cr.Close()
		a.pushToast(a.tr("终端运行库初始化失败", "Failed to Initialize Terminal"), err.Error(), "error")
		return
	}
	hdr := cr.Header()
	theme := a.terminalTheme()

	term, err := terminal.New(terminal.Options{
		Conn:            newBlockedReplayConn(),
		ResizeByConn:    true,
		NoBlink:         true,
		NoExitMessage:   true,
		Scrollback:      a.scrollbackBytes,
		ImageLimit:      -1,
		Font:            a.terminalFont(),
		Theme:           theme,
		DarkTheme:       theme,
		PaddingColor:    terminal.PaddingExtend,
		MinimumContrast: a.terminalMinimumContrast(),
	})
	if err != nil {
		_ = cr.Close()
		a.pushToast(a.tr("初始化回放终端失败", "Failed to Initialize Replay"), err.Error(), "error")
		return
	}
	term.Resize(hdr.Width, hdr.Height)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	rc := &replayController{
		recording: rec,
		recID:     rec.ID,
		hostName:  rec.HostName,
		width:     hdr.Width,
		height:    hdr.Height,
		reader:    cr,
		term:      term,
		cancel:    cancel,
		done:      done,
		speed:     2,
		speedStr:  "2x",
		changed:   make(chan struct{}),
	}
	a.replay = rc
	a.replayOpen = true

	go func() { defer close(done); a.runReplayLoop(ctx, rc) }()
}

func (a *App) runReplayLoop(ctx context.Context, rc *replayController) {
	elapsed := 0.0
	var lastUIRefresh time.Time
	for {
		if ctx.Err() != nil {
			return
		}
		ev, err := rc.reader.Next()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			rc.mu.Lock()
			if errors.Is(err, io.EOF) {
				rc.finished = true
			} else {
				rc.err = err
			}
			rc.mu.Unlock()
			if a.win != nil {
				a.win.Update(func() {})
			}
			return
		}
		if !rc.waitForEvent(ctx, ev.Time-elapsed) {
			return
		}

		elapsed = ev.Time
		rc.term.Feed([]byte(ev.Data))
		rc.mu.Lock()
		rc.progress = ev.Time
		rc.mu.Unlock()
		now := time.Now()
		if lastUIRefresh.IsZero() || now.Sub(lastUIRefresh) >= replayUIInterval {
			lastUIRefresh = now
			if a.win != nil {
				a.win.Update(func() {})
			}
		}
	}
}

func (rc *replayController) waitForEvent(ctx context.Context, remaining float64) bool {
	for {
		rc.mu.Lock()
		paused, speed, changed := rc.paused, rc.speed, rc.changed
		rc.mu.Unlock()
		if paused {
			select {
			case <-ctx.Done():
				return false
			case <-changed:
				continue
			}
		}

		delay := computeReplayDelay(remaining, 0, speed)
		if delay == 0 {
			return ctx.Err() == nil
		}
		remaining = min(remaining, delay.Seconds()*speed)
		started := time.Now()
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-changed:
			timer.Stop()
			remaining -= time.Since(started).Seconds() * speed
		case <-timer.C:
			remaining = 0
		}
	}
}

func (a *App) stopReplay() {
	hadReplay := a.replay != nil
	if a.replay != nil {
		a.replay.close()
		a.replay = nil
	}
	a.replayOpen = false
	if hadReplay {
		signalRecordingSweep(a.recordingSweepSignal)
		debug.FreeOSMemory()
	}
}

func (a *App) renderAuditModal(c *ui.Context) {
	if !a.auditOpen {
		return
	}
	cols := []ui.TableColumn{
		{Title: a.tr("时间", "Time"), Width: 155},
		{Title: a.tr("级别", "Level"), Width: 82},
		{Title: a.tr("事件", "Event"), Width: 145},
		{Title: a.tr("主机", "Host"), Width: 120},
		{Title: a.tr("来源", "Source"), Width: 110},
		{Title: a.tr("详情", "Detail")},
	}

	palette := colors(c)
	m := ui.DialogBase(c, &a.auditOpen, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 920)
		panel.Height(560)

		a.modalHeader(c, a.trf("安全审计日志 (%d 条)", "Audit Logs (%d)", len(a.auditLogs)), func() {
			a.auditOpen = false
			a.auditLogs = nil
			debug.FreeOSMemory()
		})
		ui.Row(c).Gap(7).AlignItems(ui.End).Children(func() {
			hosts := make([]store.HostLabel, 0, len(a.hosts))
			for _, host := range a.hosts {
				hosts = append(hosts, store.HostLabel{ID: host.ID, Name: host.Name})
			}
			ui.Box(c).Width(155).Children(func() {
				if labelPicker(c.Key("audit-host"), &a.auditSearch.hostID, []store.HostLabel{{Name: a.tr("所有主机", "All Hosts")}}, hosts) {
					a.applyAuditSearch()
				}
			})
			ui.Box(c).Width(135).Children(func() {
				if ui.TextInput(c.Key("audit-event"), &a.auditSearch.event).Placeholder(a.tr("事件类型", "Event type")).Submitted() {
					a.applyAuditSearch()
				}
			})
			ui.Box(c).Width(130).Children(func() {
				if ui.TextInput(c.Key("audit-from"), &a.auditSearch.from).Placeholder(a.tr("起始 YYYY-MM-DD", "From YYYY-MM-DD")).Submitted() {
					a.applyAuditSearch()
				}
			})
			ui.Box(c).Width(130).Children(func() {
				if ui.TextInput(c.Key("audit-until"), &a.auditSearch.until).Placeholder(a.tr("结束 YYYY-MM-DD", "Until YYYY-MM-DD")).Submitted() {
					a.applyAuditSearch()
				}
			})
			ui.Box(c).Grow(1).Children(func() {
				if ui.TextInput(c.Key("audit-keyword"), &a.auditSearch.keyword).Placeholder(a.tr("关键词", "Keyword")).Submitted() {
					a.applyAuditSearch()
				}
			})
			if glowPrimaryButton(c, a.tr("筛选", "Filter"), 4, 10).Clicked() {
				a.applyAuditSearch()
			}
			hasFilter := a.auditSearch.hostID != 0 || a.auditSearch.event != "" ||
				a.auditSearch.from != "" || a.auditSearch.until != "" || a.auditSearch.keyword != "" ||
				a.auditSearch.applied != (store.AuditFilter{})
			if hasFilter {
				if subtleButton(c, a.tr("重置", "Reset"), 4, 9).Clicked() {
					a.auditSearch = auditSearchState{}
					a.loadAuditPage(nil)
				}
			}
		})
		errorBanner(c, a.auditSearch.err)

		if len(a.auditLogs) == 0 {
			ui.Column(c).Grow(1).Center().Children(func() {
				ui.Text(c, a.tr("暂无审计日志", "No audit logs")).FontSize(13).TextColor(palette.TextMuted)
			})
		} else {
			a.auditState.RowHeight = 34
			ui.Table(c.Key("audit-table"), &a.auditState, cols, len(a.auditLogs), func(row, col int) {
				l := a.auditLogs[row]
				switch col {
				case 0:
					ui.Text(c, l.CreatedAt.Local().Format("2006-01-02 15:04:05")).FontSize(12).SingleLine()
				case 1:
					severityColor := palette.AccentText
					if l.Severity == "WARN" {
						severityColor = palette.Warn
					} else if l.Severity == "CRITICAL" {
						severityColor = palette.Danger
					}
					ui.Text(c, l.Severity).FontSize(12).Bold().TextColor(severityColor).SingleLine()
				case 2:
					ui.Text(c, l.EventType).FontSize(12).SingleLine()
				case 3:
					ui.Text(c, l.HostName).FontSize(12).SingleLine()
				case 4:
					ui.Text(c, l.ClientIP).FontSize(12).TextColor(palette.TextMuted).SingleLine()
				case 5:
					detail := l.Detail
					if l.RemotePath != "" {
						detail = fmt.Sprintf("%s · %s · %s", l.RemotePath, l.Result, formatByteSize(l.BytesTransferred))
						if l.TargetPath != "" {
							detail += " → " + l.TargetPath
						}
						if l.RequestedMode != "" {
							detail += " · " + l.RequestedMode
						}
						if l.Reason != "" {
							detail += " · " + l.Reason
						}
					}
					ui.Text(c, detail).FontSize(12).SingleLine().Tooltip(detail)
				}
			}).Grow(1)
		}
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Text(c, a.trf("第 %d 页", "Page %d", len(a.auditSearch.previous)+1)).FontSize(12).TextColor(palette.TextMuted)
			ui.Row(c).Gap(8).Children(func() {
				if applyDisabledButton(subtleButton(c, a.tr("上一页", "Previous"), 4, 10), len(a.auditSearch.previous) == 0).Clicked() {
					a.previousAuditPage()
				}
				if applyDisabledButton(subtleButton(c, a.tr("下一页", "Next"), 4, 10), a.auditSearch.next == nil).Clicked() {
					a.nextAuditPage()
				}
				if glowPrimaryButton(c, a.tr("导出", "Export"), 4, 10).Clicked() {
					a.beginAuditExport()
				}
			})
		})
	})

	if m.Dismissed() {
		a.auditLogs = nil
		debug.FreeOSMemory()
	}
}

func (a *App) renderRecordingsModal(c *ui.Context) {
	if !a.recordingsOpen {
		a.closeRecordingSummary()
		return
	}
	if d := a.recordingSummary; d != nil {
		a.renderRecordingSummary(c, d)
		return
	}
	cols := []ui.TableColumn{
		{Title: a.tr("会话 ID", "Session ID"), Width: 135},
		{Title: a.tr("主机", "Host"), Width: 135},
		{Title: a.tr("开始时间", "Started"), Width: 155},
		{Title: a.tr("大小", "Size"), Width: 85, Align: ui.End},
		{Title: a.tr("状态", "Status"), Width: 148},
		{Title: a.tr("操作", "Actions"), Width: 165},
	}
	if a.aiEnabled {
		cols[0].Width, cols[1].Width, cols[4].Width, cols[5].Width = 110, 120, 128, 225
	}

	m := ui.DialogBase(c, &a.recordingsOpen, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 892)
		panel.Height(520)

		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Text(c, a.trf("终端会话录像 (%d 条)", "Session Recordings (%d)", len(a.recordings))).FontSize(16).Bold().TextColor(colors(c).TextPrimary)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if subtleButton(c, a.tr("保留策略", "Retention"), 4, 10).Clicked() {
					a.openRecordingRetention()
				}
				if subtleButton(c, "×", 2, 8).Label(a.tr("关闭", "Close")).Tooltip(a.tr("关闭", "Close")).Clicked() {
					a.recordingsOpen = false
					a.recordings = nil
					a.recordingCleanup = nil
					debug.FreeOSMemory()
				}
			})
		})

		if len(a.recordings) == 0 {
			ui.Column(c).Grow(1).Center().Children(func() {
				ui.Text(c, a.tr("暂无会话录像", "No recordings")).FontSize(13).TextColor(colors(c).TextMuted)
			})
		} else {
			a.recState.RowHeight = 34
			ui.Table(c.Key("recordings-table"), &a.recState, cols, len(a.recordings), func(row, col int) {
				r := a.recordings[row]
				switch col {
				case 0:
					ui.Text(c, r.ID).FontSize(12).SingleLine().Tooltip(r.ID)
				case 1:
					ui.Text(c, r.HostName).FontSize(12).SingleLine()
				case 2:
					ui.Text(c, r.StartedAt.Local().Format("2006-01-02 15:04:05")).FontSize(12).SingleLine()
				case 3:
					ui.Text(c, formatByteSize(r.SizeBytes)).FontSize(12).SingleLine()
				case 4:
					status := a.tr("已完成", "Complete")
					switch r.State {
					case "writing":
						status = a.tr("录制中或待检查", "Writing / Pending")
					case store.RecordingStateFailed:
						status = a.tr("待重试恢复", "Recovery pending")
					case store.RecordingStateDamaged:
						status = a.tr("损坏或缺失", "Damaged / Missing")
					case "deleting":
						status = a.tr("待清理", "Deleting")
					}
					if r.Format == "cast" || r.Format == "" {
						status = a.tr("明文 · ", "Plain · ") + status
					}
					ui.Text(c, status).FontSize(12).SingleLine().Tooltip(status)
				case 5:
					rec := r
					ui.Row(c).Gap(5).Children(func() {
						switch rec.State {
						case "", "complete":
							glowPrimaryButton(c, a.tr("回放", "Replay"), 3, 10).OnClick(func() { a.startReplay(rec) })
							subtleButton(c, a.tr("导出", "Export"), 3, 10).OnClick(func() { a.beginRecordingExport(rec) })
							if a.aiEnabled && rec.SizeBytes > 0 {
								subtleButton(c, a.tr("摘要", "Summary"), 3, 8).OnClick(func() { a.openRecordingSummary(rec) })
							}
						case store.RecordingStateDamaged:
							subtleButton(c, a.tr("清理", "Clean up"), 3, 10).OnClick(func() {
								a.recordingCleanup = &recordingCleanupDialog{recording: rec, open: true}
							})
						}
					})
				}
			}).Grow(1)
		}
	})

	if m.Dismissed() {
		a.recordings = nil
		a.recordingCleanup = nil
		debug.FreeOSMemory()
	}
}

func (a *App) renderReplayModal(c *ui.Context) {
	if !a.replayOpen || a.replay == nil || a.replay.term == nil {
		return
	}
	rc := a.replay
	paused, speedStr, progress, finished, replayErr := rc.snapshot()

	m := ui.DialogBase(c, &a.replayOpen, func(backdrop, panel ui.Element) {
		styleModalPanel(c, backdrop, panel, 940)
		panel.Height(600)
		panel.OnShortcut(0, ui.KeySpace, func() {
			if !finished && replayErr == nil {
				rc.togglePaused()
			}
		})

		title := a.tr("会话回放", "Session Replay")
		if rc.hostName != "" {
			title += " · " + rc.hostName
		}
		a.modalHeader(c, title, a.stopReplay)

		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			toggleLabel := a.tr("暂停", "Pause")
			if paused {
				toggleLabel = a.tr("继续", "Resume")
			}
			if applyDisabledButton(glowPrimaryButton(c, toggleLabel, 5, 13), finished || replayErr != nil).Tooltip(a.tr("空格键暂停/继续", "Space to pause/resume")).Clicked() {
				rc.togglePaused()
			}
			if finished || replayErr != nil {
				if subtleButton(c, a.tr("重播", "Restart"), 5, 12).Clicked() {
					a.startReplay(rc.recording)
				}
			}
			curSpeed := speedStr
			if ui.Select(c.Key("replay-speed"), &curSpeed, []string{"1x", "2x", "4x"}).Label(a.tr("回放倍速", "Playback speed")).Changed() {
				rc.setSpeedLabel(curSpeed)
			}
			progText := fmt.Sprintf("%.1fs", progress)
			if finished {
				progText += a.tr(" · 已播完", " · Finished")
			}
			ui.Text(c, progText).FontSize(12).TextColor(colors(c).TextMuted)
		})
		if replayErr != nil {
			errorBanner(c, a.trf("录像回放失败：%v", "Replay failed: %v", replayErr))
		}

		current := a.replay
		if current != nil && current.term != nil {
			ui.Box(c).Grow(1).FillWidth().Border(1, colors(c).Border).Children(func() {
				terminal.View(c.Key(current), current.term).Fill()
			})
		}
	})

	if m.Dismissed() {
		a.stopReplay()
	}
}
