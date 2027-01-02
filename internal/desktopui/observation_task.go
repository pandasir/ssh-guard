package desktopui

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"
)

type observationGuard struct {
	id, host, command, rule string
	expires                 time.Time
	choice                  chan bool
}

type observationSnapshot struct {
	report                  ai.ObservationReport
	guards                  []*observationGuard
	started, next, deadline time.Time
	paused, waiting, closed bool
	used, number            int
}

type observationTask struct {
	app     *App
	id      string
	plan    observationPlan
	sources *fleetSources
	configs []sshproxy.BridgeConfig
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	wake    chan struct{}

	mu             sync.Mutex
	timeline       observationTimeline
	report         ai.ObservationReport
	alerts         ai.ObservationAlerts
	guards         []*observationGuard
	closed, paused bool
	active         context.CancelFunc
	epoch          uint64
	used, reserved int
}

func (a *App) newObservationTask(source *fleetSources, plan observationPlan, id string, now time.Time) *observationTask {
	ctx, cancel := context.WithCancel(context.Background())
	t := &observationTask{app: a, id: id, plan: plan, sources: source, ctx: ctx, cancel: cancel, done: make(chan struct{}), wake: make(chan struct{}, 1), timeline: newObservationTimeline(plan, now)}
	t.report.Start, t.report.Release = t.timeline.start, plan.release
	for i := range source.targets {
		target := &source.targets[i]
		t.report.Hosts = append(t.report.Hosts, target.alias)
		t.configs = append(t.configs, a.backgroundConfig(&target.host))
	}
	for _, check := range plan.checks {
		t.report.Checks = append(t.report.Checks, check.Name)
	}
	return t
}

func (t *observationTask) snapshot(now time.Time) observationSnapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := observationSnapshot{report: t.report, guards: slices.Clone(t.guards), paused: t.paused, closed: t.closed, used: t.used, started: t.timeline.approved, next: t.timeline.next, deadline: t.timeline.deadline(), number: t.timeline.number, waiting: t.timeline.release.IsZero()}
	if t.closed {
		return s
	}
	if s.report.End.IsZero() {
		s.report.End = t.timeline.clock(now)
	}
	if s.report.End.After(t.timeline.end) {
		s.report.End = t.timeline.end
	}
	s.report.Samples = slices.Clone(t.report.Samples)
	s.report.Events = t.alerts.Events()
	for i := range s.report.Events {
		if s.report.Events[i].Ended.After(s.report.End) {
			s.report.Events[i].Ended = s.report.End
		}
	}
	// A point reading represents its own slot only. On early stop it cannot
	// stand for the unobserved remainder of that slot.
	for i := range s.report.Samples {
		sample := &s.report.Samples[i]
		if sample.Check != "http" && sample.End.After(s.report.End) {
			sample.End = s.report.End
		}
	}
	return s
}

func (t *observationTask) interruptLocked() {
	if t.active != nil {
		t.active()
		t.active = nil
	}
	t.epoch++
	t.guards = nil
	for i := len(t.report.Samples) - 1; i >= 0 && i >= len(t.report.Samples)-len(t.plan.checks)*len(t.sources.targets); i-- {
		if t.report.Samples[i].Status == "pending" {
			t.report.Samples[i].Status = "cancelled"
		}
	}
	t.alerts.Break()
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

func (t *observationTask) finishLocked(now time.Time, reason string) {
	if t.closed || t.report.Reason != "" {
		return
	}
	t.interruptLocked()
	t.report.End = t.timeline.clock(now)
	if t.report.End.After(t.timeline.end) {
		t.report.End = t.timeline.end
	}
	t.report.Reason = reason
	t.cancel()
}

func (t *observationTask) stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.finishLocked(time.Now(), "stopped")
}

func (t *observationTask) close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	t.sources.revoked.Store(true)
	t.interruptLocked()
	t.cancel()
	t.closed = true
	t.report = ai.ObservationReport{}
	t.alerts = ai.ObservationAlerts{}
}

func (t *observationTask) setPaused(paused bool, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ctx.Err() != nil || t.paused == paused {
		return
	}
	t.interruptLocked()
	t.paused = paused
	if !paused {
		// Closing the pause after wake must not run the most recent missed
		// slot merely because it is within the timer's jitter allowance.
		t.timeline.pausedUntil = t.timeline.clock(now)
	}
}

func (t *observationTask) mark(now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ctx.Err() != nil || t.paused || !t.timeline.mark(now) {
		return false
	}
	t.interruptLocked()
	t.report.Release = t.timeline.release
	for i := range t.report.Samples {
		sample := &t.report.Samples[i]
		if sample.End.After(t.report.Release) {
			sample.End = t.report.Release
		}
	}
	return true
}

func (t *observationTask) validate(ctx context.Context) error {
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Round(0).Before(deadline.Round(0)) {
		return context.DeadlineExceeded
	}
	if err := t.app.verifyFleetSources(ctx, t.sources); err != nil {
		return err
	}
	if t.ctx.Err() != nil {
		return context.Canceled
	}
	return ctx.Err()
}

func (t *observationTask) run() {
	defer close(t.done)
	// The watcher also covers time spent in a blocked command or guard.
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-t.ctx.Done():
				return
			case <-ticker.C:
			}
			if err := t.validate(t.ctx); err != nil {
				if t.ctx.Err() == nil {
					t.close()
				}
				return
			}
			t.mu.Lock()
			now := time.Now()
			if !t.timeline.clock(now).Before(t.timeline.deadline()) && t.active != nil {
				reason := "completed"
				if t.timeline.release.IsZero() {
					reason = "no_release"
				}
				t.finishLocked(now, reason)
			}
			t.mu.Unlock()
		}
	}()
	defer func() { t.cancel(); <-watched }()
	cursors := make([]map[string]*sshproxy.ObservationCursor, len(t.sources.targets))
	for i := range cursors {
		cursors[i] = make(map[string]*sshproxy.ObservationCursor)
	}
	var epoch uint64
	for t.ctx.Err() == nil {
		t.mu.Lock()
		now := time.Now()
		point, reason := t.timeline.take(now, t.paused)
		if reason != "" {
			t.finishLocked(now, reason)
			t.mu.Unlock()
			return
		}
		if point.number == 0 {
			delay := min(500*time.Millisecond, t.timeline.next.Sub(t.timeline.clock(now)))
			t.mu.Unlock()
			select {
			case <-t.ctx.Done():
				return
			case <-t.wake:
			case <-time.After(delay):
			}
			continue
		}
		if epoch != t.epoch || point.skip != "" {
			epoch = t.epoch
			for _, state := range cursors {
				clear(state)
			}
		}
		groups := t.rowsLocked(point)
		if point.skip != "" {
			t.mu.Unlock()
			t.auditGap(point, groups)
			continue
		}
		ctx, cancel := context.WithTimeout(t.ctx, point.expires.Sub(t.timeline.clock(now)))
		t.active = cancel
		t.mu.Unlock()
		var workers sync.WaitGroup
		for index, rows := range groups {
			if len(rows) == 0 {
				continue
			}
			workers.Go(func() { t.collectHost(ctx, index, point, rows, cursors[index]) })
		}
		workers.Wait()
		cancel()
		t.mu.Lock()
		t.active = nil
		if t.plan.bytes-t.used < fleetItemLimit && !point.final && (t.timeline.next.Before(t.timeline.end) || t.timeline.finalRead) {
			t.finishLocked(time.Now(), "budget")
		}
		t.mu.Unlock()
	}
}

type observationRow struct {
	index  int
	sample ai.ObservationSample
}

func (t *observationTask) rowsLocked(pt observationPoint) [][]observationRow {
	groups := make([][]observationRow, len(t.sources.targets))
	if t.ctx.Err() != nil {
		return groups
	}
	for i, target := range t.sources.targets {
		for _, check := range t.plan.checks {
			if !pt.includes(check.Name) {
				continue
			}
			n := len(t.report.Samples)
			s := ai.ObservationSample{ID: fmt.Sprintf("E%d", n+1), Host: target.alias, Check: check.Name, Status: "pending", At: pt.at, Start: pt.at, End: pt.until, Definition: check.Name}
			if check.Name == "http" {
				s.Start, s.End = pt.from, pt.at
			}
			if pt.skip != "" {
				s.Status = pt.skip
				t.alerts.Add(s, t.plan.rules)
			}
			t.report.Samples = append(t.report.Samples, s)
			groups[i] = append(groups[i], observationRow{index: n, sample: s})
		}
	}
	return groups
}

// Missed slots are never submitted to SSH. Audit their decisions once on
// the worker so leaving a pause never blocks the UI on a database lock.
func (t *observationTask) auditGap(pt observationPoint, groups [][]observationRow) {
	ctx, cancel := context.WithTimeout(t.ctx, time.Second)
	defer cancel()
	for i, rows := range groups {
		for _, row := range rows {
			if t.app.store.RecordObservationSkip(ctx, t.sources.targets[i].host, t.id, rand.Text(), row.sample.Check, pt.number, 1, pt.skip) != nil {
				t.mu.Lock()
				t.finishLocked(time.Now(), "audit_incomplete")
				t.mu.Unlock()
				return
			}
		}
	}
}

func (t *observationTask) collectHost(ctx context.Context, index int, pt observationPoint, rows []observationRow, cursors map[string]*sshproxy.ObservationCursor) {
	target := &t.sources.targets[index]
	for _, row := range rows {
		if t.ctx.Err() != nil {
			return
		}
		item, stop := context.WithTimeout(ctx, observationTimeout)
		reply := t.collect(item, index, target, pt, row, cursors[row.sample.Check])
		stop()
		if !t.settle(ctx, row, reply) {
			return
		}
		cursors[row.sample.Check] = reply.Next
	}
}

func (t *observationTask) collect(ctx context.Context, index int, target *fleetTarget, pt observationPoint, row observationRow, previous *sshproxy.ObservationCursor) sshproxy.ObservationSample {
	op := rand.Text()
	check := row.sample.Check
	skip := func(reason string) sshproxy.ObservationSample {
		audit, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		err := t.app.store.RecordObservationSkip(audit, target.host, t.id, op, check, pt.number, 1, reason)
		return sshproxy.ObservationSample{Status: reason, AuditError: err != nil}
	}
	if check == "http" && pt.interrupted {
		return skip("paused")
	}
	if t.validate(ctx) != nil {
		if ctx.Err() != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				return skip("cancelled")
			}
			return skip("timeout")
		}
		return skip("invalid")
	}
	script, err := sshproxy.PrepareObservation(ctx, t.app.store, t.app.vault, target.host, t.plan.scope, check)
	switch {
	case errors.Is(err, sshproxy.ErrSnippetBlocked):
		return skip("blocked")
	case errors.Is(err, sshproxy.ErrDiagnosticUnavailable):
		return skip("unavailable")
	case err != nil:
		return skip("failed")
	}
	expires, _ := ctx.Deadline()
	approval := sshproxy.ObservationApproval{TaskID: t.id, OperationID: op, SessionID: target.sessionID, Sample: pt.number, Version: 1, MaxOutputBytes: fleetItemLimit, Expires: expires, Validate: t.validate, Previous: previous, From: row.sample.Start, Until: row.sample.End}
	if rule := script.Confirmation(); rule != "" {
		guard := &observationGuard{id: row.sample.ID, host: target.alias, rule: rule, expires: expires, choice: make(chan bool, 1)}
		for _, spec := range t.plan.checks {
			if spec.Name == check {
				guard.command = spec.Operation
			}
		}
		approval.Confirmed = t.confirm(ctx, guard)
		if !approval.Confirmed {
			if ctx.Err() != nil {
				return skip("expired")
			}
			return skip("unauthorized")
		}
	}
	release, err := t.app.acquireSample(ctx, target.host.ID)
	if err != nil {
		return skip("timeout")
	}
	defer release()
	t.mu.Lock()
	if ctx.Err() != nil || t.ctx.Err() != nil {
		t.mu.Unlock()
		return skip("cancelled")
	}
	if t.used+t.reserved+fleetItemLimit > t.plan.bytes || row.index >= t.plan.count {
		t.mu.Unlock()
		return skip("budget")
	}
	t.reserved += fleetItemLimit
	t.mu.Unlock()
	result := script.RunObservation(ctx, t.configs[index], target.live, approval)
	t.mu.Lock()
	t.reserved -= fleetItemLimit
	if t.ctx.Err() == nil {
		charged := min(fleetItemLimit, max(0, result.Bytes))
		if result.Truncated || result.Status != "success" && charged == 0 {
			charged = fleetItemLimit
		}
		t.used += charged
	}
	t.mu.Unlock()
	if ctx.Err() != nil && result.Status == "success" {
		return sshproxy.ObservationSample{Status: "timeout"}
	}
	return result
}

func (t *observationTask) settle(ctx context.Context, row observationRow, result sshproxy.ObservationSample) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ctx.Err() != nil || t.report.Samples[row.index].Status != "pending" {
		return false
	}
	sample := row.sample
	sample.Status = result.Status
	if !result.At.IsZero() {
		sample.At = result.At
	}
	switch {
	case ctx.Err() != nil:
		sample.Status = "timeout"
	case result.AuditError:
		sample.Status = "audit_incomplete"
	case result.Truncated:
		sample.Status = "truncated"
	case result.Status == "success":
		sample.Facts, sample.Version, sample.Source = result.Facts, result.ServiceVersion, result.SourceID
		sample.Offset, sample.EndOffset, sample.FirstError = result.Offset, result.EndOffset, result.FirstError
		if sample.Check == "resources" {
			sample.CPUReason = result.Reason
		}
	case result.Reason != "":
		sample.Status = result.Reason
	}
	t.report.Samples[row.index] = sample
	if !t.timeline.release.IsZero() && !sample.Start.Before(t.timeline.release) {
		t.alerts.Add(sample, t.plan.rules)
	}
	if result.AuditError {
		t.finishLocked(time.Now(), "audit_incomplete")
		return false
	}
	if sample.Status == "invalid" {
		t.finishLocked(time.Now(), "invalid")
		return false
	}
	return true
}

func (t *observationTask) confirm(ctx context.Context, g *observationGuard) bool {
	t.mu.Lock()
	if ctx.Err() != nil {
		t.mu.Unlock()
		return false
	}
	t.guards = append(t.guards, g)
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		t.guards = slices.DeleteFunc(t.guards, func(old *observationGuard) bool { return old == g })
		t.mu.Unlock()
	}()
	select {
	case <-ctx.Done():
		return false
	case allowed := <-g.choice:
		return allowed && ctx.Err() == nil && time.Now().Before(g.expires)
	}
}

func (t *observationTask) answerGuard(g *observationGuard, allowed bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ctx.Err() != nil || !slices.Contains(t.guards, g) || !time.Now().Before(g.expires) {
		return
	}
	t.guards = slices.DeleteFunc(t.guards, func(old *observationGuard) bool { return old == g })
	g.choice <- allowed
}
