package desktopui

import (
	"errors"
	"fmt"
	"slices"

	"ssh-guard/internal/ai"
)

func (p agentPlan) hasCheck(name string) bool {
	return slices.ContainsFunc(p.book.Steps, func(step ai.RunbookStep) bool { return step.Check == name })
}

func (p agentPlan) runbookReady() error {
	if p.book == nil {
		return nil
	}
	if err := p.book.Validate(); err != nil {
		return err
	}
	if len(p.book.Steps) > p.limit {
		return ai.ErrRunbook
	}
	for i, step := range p.book.Steps {
		if _, ok := p.permission(step.Check); !ok {
			return &ai.RunbookError{Step: i + 1, Err: ai.ErrRunbook}
		}
	}
	return nil
}

func (a *App) runbookIssue(p agentPlan) string {
	err := p.runbookReady()
	if err == nil {
		return ""
	}
	var step *ai.RunbookError
	if errors.As(err, &step) && step.Step > 0 && step.Step <= len(p.book.Steps) {
		name := p.book.Steps[step.Step-1].Check
		return fmt.Sprintf(a.tr("第 %d 步 · 请补充检查对象并选择「%s」。", "Step %d · Set the target and select “%s”."), step.Step, a.agentCheckTitle(name))
	}
	return a.tr("请核对流程和检查次数。", "Check the runbook and check limit.")
}

// Advance only through the reviewed local graph. No saved value or model
// response is ever treated as a tool call, command, or observed condition.
func (t *agentTask) nextRunbookCheckLocked() bool {
	s := &t.state
	if s.plan.book == nil {
		return false
	}
	name, err := s.plan.book.Next(memoryChecks(s.steps))
	if err != nil {
		var step *ai.RunbookError
		message := t.tr("流程已变化，请重新核对。", "Runbook changed. Review it again.")
		if errors.As(err, &step) {
			message = fmt.Sprintf(t.tr("第 %d 步未完成，请核对检查对象和证据。", "Step %d incomplete. Check the target and evidence."), step.Step)
		}
		t.transitionLocked(agentPaused, message)
		return true
	}
	if name == "" {
		return false
	}
	if _, ok := s.plan.permission(name); !ok {
		t.transitionLocked(agentPaused, t.tr("请核对流程所需的检查范围。", "Review the checks required by this runbook."))
		return true
	}
	s.current = name
	t.transitionLocked(agentChecking, "")
	return true
}

func (p *SessionTab) canReviewChange() bool {
	if p.agent == nil {
		return true
	}
	s := p.agent.snapshot()
	return s.phase >= agentClarify && s.phase != agentInvalid && s.mayReviewChange(p.agent.english)
}

func (s agentSnapshot) mayReviewChange(english bool) bool {
	if s.plan.book == nil {
		return true
	}
	if !s.plan.repair || s.phase != agentFinished || agentPortMismatch(s.steps, english) == "" {
		return false
	}
	next, err := s.plan.book.Next(memoryChecks(s.steps))
	return next == "" && err == nil && s.synthesized
}

func currentPortMatch(steps []agentEvidence, english bool) string {
	var config, service agentEvidence
	for _, step := range steps {
		if !step.complete() || step.facts["instance_match"] != 1 {
			continue
		}
		switch step.name {
		case "config":
			config = step
		case "service":
			service = step
		}
	}
	port := config.facts["config_port"]
	if port <= 0 || port != service.facts["listen_port"] || service.facts["service_active"] != 1 {
		return ""
	}
	format := "本次配置和监听端口均为 %d，已排除端口不一致。[%s] [%s]"
	if english {
		format = "Configuration and listener both use %d. Port mismatch ruled out. [%s] [%s]"
	}
	return fmt.Sprintf(format, port, config.id, service.id)
}

func (m *memoryReview) initialPath() string {
	if m.book == nil || m.book.DirectoryID == "" {
		return ""
	}
	i := slices.IndexFunc(m.items, func(ref memoryReference) bool { return ref.selected && ref.id == m.book.DirectoryID })
	if i < 0 {
		return ""
	}
	return m.items[i].directory
}
