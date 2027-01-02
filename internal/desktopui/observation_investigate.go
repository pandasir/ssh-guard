package desktopui

import (
	"context"
	"slices"
	"strings"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/store"
)

// A handoff uses facts that are already on screen. Even a single selected
// row remains derived from every original host and jump in the comparison.
func (a *App) investigateObservation(d *observationView, r ai.ObservationReport) {
	if a.observation != d || !a.observationSourceCurrent(d.sources) {
		return
	}
	var pane *SessionTab
	for _, target := range d.sources.targets {
		if target.alias != d.host {
			continue
		}
		for _, p := range a.tabs {
			if p.host.ID != target.host.ID || p.ephemeral || !canMonitor(p) || !p.host.SameSSHRoute(target.host) {
				continue
			}
			if target.live == nil || p.conn.liveSession() == target.live {
				pane = p
				break
			}
		}
	}
	if pane == nil || pane.agent != nil || pane.repair != nil || a.hasSecurityPromptOpen(pane) {
		d.err = a.tr("请连接所选主机并结束该窗格的当前任务。", "Connect to the selected host and finish its current task.")
		return
	}
	var evidence string
	if d.selected != "" {
		evidence = observationPrompt(r, d.selected, d.host, d.reference, a.isEnglish())
	} else {
		r.Hosts = []string{d.host}
		if d.reference != "" {
			r.Hosts = append(r.Hosts, d.reference)
		}
		evidence = r.Summary(a.isEnglish())
	}
	if strings.TrimSpace(evidence) == "" || len(evidence) > ai.MaxTextBytes {
		d.err = a.tr("请先选择一项已完成的样本。", "Select a completed sample first.")
		return
	}
	attachment := aiAttachment{label: a.tr("观察证据", "Observation evidence") + " · " + d.host, text: evidence, comparison: d.sources}
	a.hideObservation()
	a.closeFleet()
	a.closeAIChat()
	a.focusTerminalPane(pane)
	a.fileWorkspace = false
	a.openAIChat(true)
	if a.aiChat == nil || a.aiChat.pane != pane {
		return
	}
	chat := a.aiChat
	chat.diagnose = true
	chat.question = a.tr("请用本次检查核实异常原因。", "Investigate the incident with fresh evidence.")
	chat.attachments.items = []aiAttachment{attachment}
}

func (a *App) bindObservationReferences(d *aiChatPanel) error {
	d.comparison = nil
	var parents []*fleetSources
	add := func(parent *fleetSources) {
		if parent != nil && !slices.Contains(parents, parent) {
			parents = append(parents, parent)
		}
	}
	for _, item := range d.attachments.items {
		add(item.comparison)
	}
	if d.priorMemory != nil {
		for _, parent := range d.priorMemory.comparisons {
			add(parent)
		}
	}
	for i, turn := range d.pane.conversation.turns {
		if d.useTurn[i] && turn.memory != nil {
			for _, parent := range turn.memory.comparisons {
				add(parent)
			}
		}
	}
	if len(parents) == 0 {
		return nil
	}
	source, err := a.bindAgent(d.pane, d.settings)
	if err != nil {
		return err
	}
	if ref := d.memorySource(); ref != nil {
		source.memory, source.origins = ref.memory, ref.origins
	}
	source.comparisons = parents
	if a.verifyFleetSources(context.Background(), source) != nil {
		return store.ErrAISettingsChanged
	}
	d.comparison = source
	return nil
}

func (a *App) checkComparison(d *aiChatPanel) bool {
	if d.comparison == nil || a.memoryCurrent(d.pane, d.comparison) {
		return true
	}
	d.stop()
	d.comparison, d.review, d.memory = nil, nil, nil
	d.preview, d.reviewedQuestion = "", ""
	d.err = a.tr("观察来源已失效，可移除引用后重新排查。", "Observation source expired. Remove the reference to start fresh.")
	return false
}
