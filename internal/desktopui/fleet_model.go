package desktopui

import (
	"encoding/json"
	"strings"

	"ssh-guard/internal/ai"
)

type fleetMessageReview struct {
	advice   bool
	body     string
	evidence []ai.FleetResult
	request  *aiRequest
}

func (d *fleetDialog) discardMessage() {
	if m := d.message; m != nil {
		if m.request != nil {
			m.request.cancel()
		}
		*m = fleetMessageReview{}
		d.message = nil
	}
}

// Only these fields can enter model context. In particular, the original
// script, inventory records, credentials and raw errors are not model inputs.
type fleetEvidence struct {
	ID        string `json:"id"`
	Host      string `json:"host"`
	Check     string `json:"check"`
	Status    string `json:"status"`
	Truncated bool   `json:"truncated,omitempty"`
	Output    string `json:"output,omitempty"`
}

func (d *fleetDialog) buildMessage(advice bool) (*fleetMessageReview, error) {
	var err error
	content := struct {
		Hosts    []string        `json:"hosts"`
		Question string          `json:"question,omitempty"`
		Evidence []fleetEvidence `json:"evidence,omitempty"`
	}{Hosts: d.hosts}
	content.Question, err = d.redact(strings.TrimSpace(d.question))
	if err != nil {
		return nil, err
	}
	review := &fleetMessageReview{advice: advice}
	size := len(content.Question)
	for _, r := range d.latest {
		if !d.include[r.ID] {
			continue
		}
		item := fleetEvidence{ID: r.ID, Host: r.Host, Check: r.Check, Status: r.Status, Truncated: r.Truncated}
		if r.AuditError {
			item.Status = "audit_incomplete"
		}
		if r.Status == "success" && !r.Truncated && !r.AuditError {
			item.Output, err = d.redact(r.Output)
			if err != nil {
				return nil, err
			}
		}
		size += len(item.Output) + len(item.Host) + len(item.ID) + len(item.Check) + len(item.Status)
		if size > ai.MaxTextBytes {
			return nil, ai.ErrPreviewSize
		}
		content.Evidence = append(content.Evidence, item)
		review.evidence = append(review.evidence, r)
	}
	body, err := json.MarshalIndent(content, "", "  ")
	if err != nil {
		return nil, ai.ErrSensitive
	}
	if len(body) > ai.MaxTextBytes {
		return nil, ai.ErrPreviewSize
	}
	review.body = string(body)
	return review, nil
}

func (a *App) previewFleetMessage(d *fleetDialog, advice bool) {
	if d.page != fleetOverview || !a.fleetAccess(d) {
		return
	}
	if !advice && strings.TrimSpace(d.question) == "" {
		d.err = a.tr("请输入排障问题。", "Enter a diagnostic question.")
		return
	}
	m, err := d.buildMessage(advice)
	if err != nil {
		d.err = a.aiRequestError(err)
		return
	}
	if advice && len(m.evidence) == 0 {
		d.err = a.tr("请选择要分析的结果。", "Select results to analyze.")
		return
	}
	a.touchActivity()
	d.message, d.page, d.err = m, fleetMessage, ""
}

func (a *App) sendFleetMessage(d *fleetDialog, m *fleetMessageReview) {
	if d.page != fleetMessage || m == nil || m != d.message || m.request != nil || !a.fleetAccess(d) {
		return
	}
	system := ai.FleetPlanPrompt(a.isEnglish())
	if m.advice {
		system = ai.FleetAdvicePrompt(a.isEnglish())
	}
	req, err := a.startModelRequest(d.settings, system, m.body)
	if err != nil {
		a.fleetModelError(d, err)
		return
	}
	m.request = req
	d.err = ""
}

func (a *App) fleetModelError(d *fleetDialog, err error) {
	d.message = nil
	d.modelError = true
	d.err = a.aiRequestError(err)
	d.page = fleetOverview
	a.updateFleetReport(d)
}

func (a *App) pollFleetMessage(d *fleetDialog) {
	m := d.message
	if m == nil || m.request == nil {
		return
	}
	raw, done, err := m.request.snapshot()
	if !done {
		return
	}
	if !a.fleetAccess(d) {
		return
	}
	d.message = nil
	d.modelError = false
	if err != nil {
		a.fleetModelError(d, err)
		return
	}
	if m.advice {
		proposals, err := ai.ParseFleetAdvice(raw, m.evidence)
		if err != nil {
			a.fleetModelError(d, err)
			return
		}
		for i := range proposals {
			proposals[i], err = proposals[i].Redacted(d.redact)
			if err != nil {
				a.fleetModelError(d, err)
				return
			}
		}
		d.advice = proposals
		d.page = fleetSuggestions
		a.updateFleetReport(d)
		return
	}
	plan, err := ai.ParseFleetPlan(raw, d.hosts)
	if err != nil {
		a.fleetModelError(d, err)
		return
	}
	for i := range plan.Steps {
		plan.Steps[i].Purpose, err = d.redact(plan.Steps[i].Purpose)
		if err != nil {
			a.fleetModelError(d, err)
			return
		}
	}
	a.reviewFleetPlan(d, plan, "")
}

func (a *App) pollFleet(d *fleetDialog) {
	if !a.pollFleetSources(d) {
		return
	}
	switch d.page {
	case fleetMessage:
		a.pollFleetMessage(d)
	case fleetAuthorization:
		a.pollFleetReview(d)
	case fleetProgress:
		a.pollFleetRun(d)
	case fleetReportPage:
		a.pollFleetExport(d)
	}
}
