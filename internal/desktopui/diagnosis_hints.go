package desktopui

import (
	"context"
	"fmt"
	"time"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

// Local hints carry no terminal text. Resolve command evidence only when the
// user chooses the action, including when selected via the command palette.
type failedCommandHint struct {
	attempt   uint64
	sessionID string
	event     sshproxy.CommandCompletion
	access    hintAccess
}

type hintAccess struct {
	until   time.Time
	allowed bool
}

// Avoid re-reading the vault every frame. The actual action verifies the
// full route, SSH connection and current model policy independently.
func (a *App) canOfferDiagnosis(p *SessionTab, access *hintAccess) bool {
	if !a.canDiagnose(p) || a.hasBlockingDialog(p) || p.agent != nil || p.repair != nil || p.agentExcerpt != nil || !a.canAttachTerminal(p) {
		return false
	}
	if d := a.aiChat; d != nil && (d.pane != p || d.request != nil || d.preview != "" || d.review != nil || d.question != "" || len(d.attachments.items) > 0 || d.memory != nil) {
		return false
	}
	if time.Now().After(access.until) {
		_, _, reason := a.aiAccess(p)
		access.allowed = reason == ""
		access.until = time.Now().Add(time.Second)
	}
	return access.allowed
}

func (a *App) clearDiagnosisHints() {
	for _, pane := range a.tabs {
		pane.failedCommand = nil
	}
	if a.monitor != nil {
		a.monitor.alerts = [2]monitorAlert{}
	}
}

func (a *App) rememberFailedCommand(p *SessionTab, ev sshproxy.CommandCompletion) {
	if !a.aiEnabled || p.conn == nil || !ev.HasCode || ev.ExitCode == 0 || ev.Sequence == 0 || !supportsBackground(p.host) || p.ephemeral {
		return
	}
	live := p.conn.liveSession()
	if !live.TerminalContextReady() {
		return
	}
	if latest, ok := live.LastCommandCompletion(); !ok || latest != ev {
		return
	}
	p.failedCommand = &failedCommandHint{attempt: p.dialAttempt, sessionID: live.SessionID(), event: ev}
}

func (a *App) commandHint(p *SessionTab) *failedCommandHint {
	if p == nil || p.failedCommand == nil {
		return nil
	}
	h := p.failedCommand
	if p.conn == nil || p.dialAttempt != h.attempt {
		p.failedCommand = nil
		return nil
	}
	live := p.conn.liveSession()
	if !live.TerminalContextReady() || live.SessionID() != h.sessionID {
		p.failedCommand = nil
		return nil
	}
	if latest, ok := live.LastCommandCompletion(); !ok || latest != h.event {
		p.failedCommand = nil
		return nil
	}
	if !a.canOfferDiagnosis(p, &h.access) {
		return nil
	}
	return h
}

func (h *failedCommandHint) record(p *SessionTab) sshproxy.CommandRecord {
	live := p.conn.liveSession()
	if live != nil && live.SessionID() == h.sessionID {
		for _, record := range live.RecentCommands() {
			if record.Sequence == h.event.Sequence {
				return record
			}
		}
	}
	return sshproxy.CommandRecord{}
}

func (a *App) renderFailedCommand(c *ui.Context, p *SessionTab, bounds ui.Rect) {
	if a.commandPalette != nil || a.terminalFind != nil || a.history.suggestion != nil || p.snippet != nil {
		return
	}
	h := a.commandHint(p)
	if h == nil {
		return
	}
	top, size := float32(8), float32(20)
	if grid, ok := any(p.term).(interface {
		CommandRow(uint64) (float32, float32, bool)
	}); ok {
		if y, height, found := grid.CommandRow(h.record(p).ID); found {
			if y < 0 || y+height > bounds.H {
				return
			}
			size = min(size, height)
			top = y + (height-size)/2
		}
	}
	label := a.tr("排查失败命令", "Diagnose failed command")
	button := iconToolButtonWithTip(c.Key(h), iconAgent, label, label+" · "+a.commandResult(h.event), false)
	button.Absolute().Right(10).Top(top).ZIndex(1).Size(size, size).KeepFocus().Background(colors(c).ModalBg)
	if button.Clicked() {
		a.diagnoseFailedCommand(p, h)
	}
}

func (a *App) openHintDraft(p *SessionTab, question string) *aiChatPanel {
	if a.hasBlockingModal(p) || !a.canDiagnose(p) {
		return nil
	}
	settings, _, reason := a.aiAccess(p)
	if reason != "" {
		return nil
	}
	if _, err := a.bindAgent(p, settings); err != nil {
		return nil
	}
	if a.aiChat == nil {
		a.openAIChat(true)
	}
	d := a.aiChat
	if d == nil || d.pane != p || !a.checkAIChat(d) {
		return nil
	}
	a.selectAgentMode(d, true)
	d.question = question
	return d
}

func (a *App) diagnoseFailedCommand(p *SessionTab, h *failedCommandHint) {
	if h == nil || a.commandHint(p) != h {
		return
	}
	d := a.openHintDraft(p, a.tr("这条命令为什么失败？", "Why did this command fail?"))
	if d == nil {
		return
	}
	p.failedCommand = nil
	record := h.record(p)
	grid, ok := any(p.term).(commandGrid)
	if ok && record.HistoryID != 0 && !a.termPrefs.DisableHistory && supportsHistory(p) {
		entries, err := a.store.CommandHistoryByIDs(context.Background(), a.vault, p.host, []int64{record.HistoryID})
		defer store.ClearHistoryBuffers(entries)
		if err == nil && len(entries) == 1 {
			item, err := a.commandEvidence(grid, record, string(entries[0].Command))
			if err == nil && item.text != "" {
				a.addAIAttachment(p, &d.attachments, item)
				if len(d.attachments.items) > 0 {
					return
				}
			}
		}
	}
	// No trustworthy anchor: keep only structural metadata. A later selection
	// must be made explicitly in the same pane through Add Context.
	a.addAIAttachment(p, &d.attachments, aiAttachment{label: a.tr("命令结果", "Command Result"), text: a.commandResult(h.event)})
	d.attachments.err = a.tr("无法定位原输出。请手动选中后从「添加上下文」加入。", "Select the command output manually, then use Add Context.")
}

const (
	alertCPU = iota
	alertMemory
)

// Keep the most recent pair in a continuous episode, with a single action
// until the metric recovers or the sampling sequence breaks.
type monitorAlert struct {
	previous, at  time.Time
	before, value float64
	used          bool
	access        hintAccess
}

func (m *monitorAlert) record(at time.Time, value float64) {
	if !(value >= 90 && value <= 100) {
		*m = monitorAlert{}
		return
	}
	if at.Sub(m.at) > 2*monitorInterval || !at.After(m.at) {
		*m = monitorAlert{}
	}
	m.previous, m.at = m.at, at
	m.before, m.value = m.value, value
}

func (a *App) metricHint(panel *monitorPanel, metric int) bool {
	if panel == nil || a.monitor != panel || panel.err != nil || panel.paused.Load() {
		return false
	}
	m := &panel.alerts[metric]
	if m.used || m.previous.IsZero() || time.Since(m.at) > 2*monitorInterval || time.Since(m.at) < 0 {
		return false
	}
	p := panel.pane
	return p != nil && p.conn != nil && panel.live != nil && p.conn.liveSession() == panel.live && a.canOfferDiagnosis(p, &m.access)
}

func (a *App) metricHintTitle(metric int) string {
	if metric == alertCPU {
		return a.tr("排查 CPU 高占用", "Diagnose high CPU usage")
	}
	return a.tr("排查内存高占用", "Diagnose high memory usage")
}

func (a *App) renderMonitorAlert(c *ui.Context, panel *monitorPanel, metric int) {
	if a.commandPalette != nil || a.terminalFind != nil || !a.metricHint(panel, metric) {
		return
	}
	m := &panel.alerts[metric]
	c.After(2*monitorInterval - time.Since(m.at))
	if iconToolButton(c.Key(metric), iconAgent, a.metricHintTitle(metric), false).Size(20, 20).KeepFocus().Clicked() {
		a.diagnoseMetric(panel, metric, m.at)
	}
}

func (a *App) diagnoseMetric(panel *monitorPanel, metric int, at time.Time) {
	if !a.metricHint(panel, metric) {
		return
	}
	m := &panel.alerts[metric]
	if m.at != at {
		return
	}
	d := a.openHintDraft(panel.pane, a.metricHintTitle(metric))
	if d == nil {
		return
	}
	name := "CPU"
	if metric == alertMemory {
		name = a.tr("内存", "Memory")
	}
	text := fmt.Sprintf("%s · %.1f%%\n%s · %.1f%%", m.previous.Format(time.RFC3339Nano), m.before, m.at.Format(time.RFC3339Nano), m.value)
	a.addAIAttachment(panel.pane, &d.attachments, aiAttachment{label: name, text: text})
	m.used = true
}

func (a *App) appendDiagnosisHints(items []paletteItem, p *SessionTab, category string) []paletteItem {
	if h := a.commandHint(p); h != nil {
		items = append(items, paletteItem{id: "action:diagnose_failure", title: a.tr("排查失败命令", "Diagnose failed command"), category: category, keywords: "AI exit error 命令失败 退出码", run: func() { a.diagnoseFailedCommand(p, h) }})
	}
	panel := a.monitor
	if panel != nil && panel.pane == p {
		for metric := range panel.alerts {
			if !a.metricHint(panel, metric) {
				continue
			}
			at := panel.alerts[metric].at
			items = append(items, paletteItem{id: fmt.Sprintf("action:diagnose_metric_%d", metric), title: a.metricHintTitle(metric), category: category, keywords: "AI 资源监控 monitor", run: func() { a.diagnoseMetric(panel, metric, at) }})
		}
	}
	return items
}
