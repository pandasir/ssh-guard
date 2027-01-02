package desktopui

import (
	"context"
	"slices"
	"time"

	"ssh-guard/internal/ai"
)

type fleetReview struct {
	cancel   context.CancelFunc
	prepared <-chan fleetPreparation
	run      *fleetRun
	plan     ai.FleetPlan
	retryID  string
	changes  []string
}

type fleetPreparation struct {
	run *fleetRun
	err error
}

type fleetProgressState struct {
	cancel    context.CancelFunc
	updates   <-chan ai.FleetResult
	stoppedAt time.Time
	// Reserve a stable slot for each item. Concurrent completions cannot
	// reorder evidence IDs, even when one host is much faster than another.
	slots map[string]int
	first int
}

// Tag only the authentication challenges originating from this exact run.
type fleetAuthKey struct{}

func (a *App) reviewFleetPlan(d *fleetDialog, plan ai.FleetPlan, retryID string) {
	if !a.fleetAccess(d) || d.running != nil || d.message != nil {
		return
	}
	if d.review != nil {
		d.review.cancel()
	}
	ctx, cancel := context.WithCancel(d.ctx)
	prepared := make(chan fleetPreparation, 1)
	r := &fleetReview{cancel: cancel, prepared: prepared, plan: plan, retryID: retryID}
	if retryID == "" {
		if last := d.lastPlan(); len(last.Steps) > 0 {
			r.changes = a.fleetChanges(last, plan)
		}
	}
	d.version++
	d.review, d.page, d.err = r, fleetAuthorization, ""
	id, version, revision := d.id, d.version, d.settings.Revision
	targets, previous := slices.Clone(d.targets), slices.Clone(d.results)
	a.trackTeardown(func() {
		run, err := a.prepareFleetRun(ctx, id, version, targets, revision, plan, previous, retryID)
		if ctx.Err() == nil {
			prepared <- fleetPreparation{run, err}
		}
	})
}

func (d *fleetDialog) lastPlan() ai.FleetPlan {
	for i := len(d.results) - 1; i >= 0; i-- {
		if version := d.results[i].SourceVersion; version > 0 {
			return d.plans[version]
		}
	}
	return ai.FleetPlan{}
}

func (a *App) retryFleetItem(d *fleetDialog, result ai.FleetResult) {
	if a.fleet != d || d.page != fleetOverview || result.TaskID != d.id || result.Version == 0 || !retryableFleetStatus(result.Status) ||
		d.byID[result.ID] != result || !slices.Contains(d.latest, result) {
		return
	}
	plan, ok := d.plans[result.SourceVersion]
	if ok {
		a.reviewFleetPlan(d, plan, result.ID)
	}
}

func (a *App) pollFleetReview(d *fleetDialog) {
	r := d.review
	if r == nil || r.prepared == nil || a.hasSecurityPromptOpen(a.activeSessionTab()) {
		return
	}
	select {
	case outcome := <-r.prepared:
		r.prepared = nil
		if !a.fleetAccess(d) {
			return
		}
		if outcome.err != nil {
			r.cancel()
			d.page, d.review = fleetOverview, nil
			d.err = a.tr("预检失败，请核对目标和计划。", "Preflight failed. Review the targets and plan.")
			return
		}
		r.run = outcome.run
	default:
	}
}

// Plan approval and a guard override are two distinct decisions. Any selected
// item with an outstanding confirmation keeps the submit button disabled.
func fleetSelection(run *fleetRun) (count int, ready bool) {
	available := 0
	ready = true
	for _, item := range run.items {
		if item.result.Status != "" {
			continue
		}
		available++
		if !item.authorized {
			continue
		}
		if item.confirmation != "" && !item.confirmed {
			ready = false
		}
		count++
	}
	return count, ready && (count > 0 || available == 0)
}

func (a *App) authorizeFleet(d *fleetDialog, review *fleetReview) {
	if review == nil || d.review != review || review.run == nil || d.running != nil || d.page != fleetAuthorization {
		return
	}
	run := review.run
	if _, ok := fleetSelection(run); !ok || !time.Now().Before(run.expires) || !a.fleetAccess(d) {
		return
	}
	progress := &fleetProgressState{slots: make(map[string]int), first: len(d.results)}
	ctx, cancel := context.WithCancel(context.WithValue(d.ctx, fleetAuthKey{}, progress))
	results, err := a.startFleetRun(ctx, run)
	if err != nil {
		cancel()
		review.cancel()
		d.page, d.review, d.err = fleetOverview, nil, a.aiSourceError()
		return
	}
	a.touchActivity()
	review.cancel()
	if review.retryID == "" {
		d.plans[d.version] = review.plan
	}
	progress.cancel, progress.updates = cancel, results
	for _, item := range run.items {
		progress.slots[item.result.ID] = len(d.results)
		d.results = append(d.results, item.result)
	}
	d.page, d.running, d.review = fleetProgress, progress, nil
	d.advice = nil
	d.stopped, d.modelError = false, false
	d.report, d.err = "", ""
}

func (a *App) pollFleetRun(d *fleetDialog) {
	progress := d.running
	if progress == nil {
		return
	}
	for {
		select {
		case result, more := <-progress.updates:
			if !more {
				progress.cancel()
				for _, slot := range progress.slots {
					d.results[slot].Status = "unknown"
					d.results[slot].At = time.Now()
				}
				d.running = nil
				d.page = fleetOverview
				if a.pollFleetSources(d) {
					a.updateFleetResults(d)
				}
				return
			}
			slot, ok := progress.slots[result.ID]
			if !ok || result.TaskID != d.id || result.Version != d.version {
				continue
			}
			original := d.results[slot]
			if original.Host != result.Host || original.Check != result.Check || original.Attempt != result.Attempt || original.Step != result.Step || original.SourceVersion != result.SourceVersion {
				continue
			}
			if d.stopped && (result.At.IsZero() || result.At.After(progress.stoppedAt)) {
				result.Output = ""
				if result.Status == "success" {
					result.Status = "unknown"
				}
			}
			d.results[slot] = result
			delete(progress.slots, result.ID)
		default:
			return
		}
	}
}

func (a *App) stopFleet(d *fleetDialog) {
	if a.fleet != d {
		return
	}
	if d.running != nil {
		if d.stopped {
			return
		}
		d.running.stoppedAt = time.Now()
		d.stopped = true
		d.running.cancel()
		return
	}
	d.discardMessage()
	if d.review != nil {
		d.review.cancel()
	}
	d.message, d.review, d.page = nil, nil, fleetOverview
	d.stopped = true
	a.updateFleetReport(d)
}

func (a *App) fleetCondition(s ai.FleetStep) string {
	switch s.Condition {
	case "success":
		return a.trf("步骤 %d 成功后", "After step %d succeeds", s.After)
	case "root_gte":
		return a.trf("步骤 %d 根分区使用率 ≥ %d%%", "Step %d root usage ≥ %d%%", s.After, s.Threshold)
	default:
		return a.tr("直接检查", "Unconditional")
	}
}

func (a *App) fleetChanges(old, next ai.FleetPlan) []string {
	var changes []string
	match := func(plan ai.FleetPlan, host, check string) (int, ai.FleetStep) {
		for i, step := range plan.Steps {
			if step.Check == check && slices.Contains(step.Hosts, host) {
				return i + 1, step
			}
		}
		return 0, ai.FleetStep{}
	}
	for i, s := range next.Steps {
		for _, host := range s.Hosts {
			pos, prev := match(old, host, s.Check)
			name := host + " · " + ai.FleetCheckName(s.Check, a.isEnglish())
			switch {
			case pos == 0:
				changes = append(changes, a.tr("新增 ", "Added ")+name)
			case pos != i+1 || s.Purpose != prev.Purpose || s.Condition != prev.Condition || s.Threshold != prev.Threshold || s.After != prev.After:
				changes = append(changes, a.trf("调整 %s · 步骤 %d → %d · %s → %s", "Changed %s · step %d → %d · %s → %s", name, pos, i+1, a.fleetCondition(prev), a.fleetCondition(s)))
			}
		}
	}
	for _, s := range old.Steps {
		for _, host := range s.Hosts {
			if pos, _ := match(next, host, s.Check); pos == 0 {
				changes = append(changes, a.tr("移除 ", "Removed ")+host+" · "+ai.FleetCheckName(s.Check, a.isEnglish()))
			}
		}
	}
	return changes
}
