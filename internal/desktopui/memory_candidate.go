package desktopui

import (
	"context"
	"slices"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func memoryChecks(steps []agentEvidence) []ai.MemoryCheck {
	var checks []ai.MemoryCheck
	for _, e := range steps {
		if e.removed || e.stale {
			continue
		}
		status := e.status
		if e.auditError {
			status = "audit_incomplete"
		} else if e.truncated || e.facts["partial"] != 0 {
			status = "partial"
		}
		checks = append(checks, ai.MemoryCheck{Name: e.name, Status: status, Facts: e.facts})
	}
	return checks
}

// Never use conversation text, command/output history, editor contents, file
// names or audit records as input to a long-lived task summary.
func (a *App) memoryCandidate(p *SessionTab, asBook bool) *memoryDraft {
	if !a.canDiagnose(p) {
		return nil
	}
	var checks []ai.MemoryCheck
	var actions []ai.MemoryAction
	var service, directory string
	var source *fleetSources
	origin := "diagnose"
	if t := p.agent; t != nil {
		s := t.snapshot()
		if s.phase != agentFinished {
			return nil
		}
		checks = memoryChecks(s.steps)
		source, service = t.sources, s.plan.scope.Service
		if slices.ContainsFunc(checks, func(c ai.MemoryCheck) bool { return c.Name == "directory" || c.Name == "filesystem" }) {
			directory = s.plan.scope.Path
		}
	}
	if r := p.repair; r != nil {
		if r.phase != repairResult || r.job != nil {
			return nil
		}
		source, origin = r.source, "agent"
		if r.observations != nil {
			checks = r.observations
		}
		for _, result := range r.results {
			actions = append(actions, ai.MemoryAction{Kind: result.kind, Status: result.status})
		}
	}
	if source == nil || !a.fleetAttemptCurrent(source.live[0]) || a.verifyFleetSources(context.Background(), source) != nil {
		return nil
	}
	task := ai.MemoryCandidate(service, checks, actions)
	if len(task.Checks)+len(task.Actions) == 0 {
		return nil
	}
	task.Source, task.At = origin, time.Now().UTC()
	if task.Hypothesis == "Nginx upstream port mismatch" {
		task.Hypothesis = a.tr("Nginx 上游端口不一致", task.Hypothesis)
	}
	if asBook {
		book := ai.NewRunbook(task)
		if len(book.Steps) == 0 {
			return nil
		}
		return &memoryDraft{source: source, book: &book}
	}
	draft := &memoryDraft{source: source, task: &task}
	// Do not turn a directory borrowed from a previous, more restricted
	// route into a new fact under today's policy.
	if directory != "" && source.memory == nil {
		draft.facts = append(draft.facts, ai.MemoryFact{Kind: "directory", Value: directory})
	}
	for _, check := range task.Checks {
		if check.Status != "success" {
			continue
		}
		switch check.Name {
		case "container":
			draft.facts = append(draft.facts, ai.MemoryFact{Kind: "deployment", Value: "Docker"})
		case "service":
			draft.facts = append(draft.facts, ai.MemoryFact{Kind: "environment", Value: "systemd"})
		}
	}
	return draft
}

func (a *App) memoryMenu(c *ui.Context, d *aiChatPanel) {
	p := d.pane
	if !a.canDiagnose(p) || d.request != nil || d.review != nil || d.preview != "" {
		return
	}
	iconToolButton(c.Key("memory"), iconMoreSVG, a.tr("记忆与流程", "Memory and runbooks"), false).Menu(func(menu *ui.Menu) {
		var draft *memoryDraft
		if d.diagnose {
			draft = a.memoryCandidate(p, false)
		}
		if draft != nil {
			if menu.Item(a.tr("记住…", "Remember…")).Chosen() {
				a.openHostMemory(draft.source.live[0].host, p, draft)
				return
			}
			if len(draft.task.Checks) > 0 && menu.Item(a.tr("保存为流程…", "Save as runbook…")).Chosen() {
				if book := a.memoryCandidate(p, true); book != nil {
					a.openHostMemory(book.source.live[0].host, p, book)
				}
				return
			}
			menu.Separator()
		}
		if menu.Item(a.tr("主机记忆…", "Host memory…")).Chosen() {
			source, err := a.bindAgent(p, d.settings)
			if err != nil {
				d.err = a.aiSourceError()
				return
			}
			a.openHostMemory(source.live[0].host, p, nil)
		}
	})
}

func usesMemory(source *fleetSources, hostID int64) bool {
	return source != nil && source.memory != nil && source.memory.HostID == hostID
}

func (a *App) watchMemory(ctx context.Context, source *fleetSources, cancel context.CancelFunc) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if a.verifyFleetSources(ctx, source) != nil {
				cancel()
				return
			}
		}
	}
}

func (a *App) invalidateMemory(hostID int64) {
	if d := a.aiChat; d != nil && d.pane.host.ID == hostID {
		if d.memory != nil || d.memorySource() != nil || d.review != nil && usesMemory(d.review.source, hostID) {
			d.clearDraft()
		}
		if d.pane.agent != nil && usesMemory(d.pane.agent.sources, hostID) {
			d.details = agentDetails{}
		}
	}
	for _, p := range a.tabs {
		if p.host.ID != hostID {
			continue
		}
		if p.agent != nil && usesMemory(p.agent.sources, hostID) {
			a.returnMemoryDraft(p)
			p.closeAgent()
		} else if p.repair != nil && usesMemory(p.repair.source, hostID) {
			a.returnMemoryDraft(p)
			p.closeRemediation()
		}
		if h := p.conversation; h != nil {
			h.turns = slices.DeleteFunc(h.turns, func(t aiTurn) bool { return t.memory != nil })
			if d := a.aiChat; d != nil && d.pane == p {
				d.useTurn = [maxChatTurns]bool{}
			}
		}
	}
}

func (a *App) memoryCurrent(p *SessionTab, source *fleetSources) bool {
	if source == nil || !a.canDiagnose(p) || len(source.live) != 1 {
		return false
	}
	target := source.live[0]
	return target.host.ID == p.host.ID && target.conn == p.conn && target.attempt == p.dialAttempt &&
		a.fleetAttemptCurrent(target) && a.verifyFleetSources(context.Background(), source) == nil
}

func (a *App) checkChatMemory(d *aiChatPanel) bool {
	if d.memory != nil && !a.memoryCurrent(d.pane, d.memory.source) || d.priorMemory != nil && !a.memoryCurrent(d.pane, d.priorMemory) {
		a.invalidateMemory(d.pane.host.ID)
		d.err = a.memoryError(store.ErrHostMemoryChanged)
		return false
	}
	for _, t := range d.pane.conversation.turns {
		if t.memory != nil && !a.memoryCurrent(d.pane, t.memory) {
			a.invalidateMemory(d.pane.host.ID)
			d.clearDraft()
			d.err = a.memoryError(store.ErrHostMemoryChanged)
			return false
		}
	}
	return true
}
