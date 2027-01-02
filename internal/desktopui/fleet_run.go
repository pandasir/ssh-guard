package desktopui

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"
)

const (
	fleetOutputLimit = 4 << 20
	fleetItemLimit   = sshproxy.MaxDiagnosticOutputBytes
	fleetParallelism = 4
)

// The monitor, one-shot fleet checks and scheduled observations share a
// four-host limit. Waiting for a busy host never occupies another slot.
type sampleSlots struct {
	mu      sync.Mutex
	active  map[int64]bool
	changed chan struct{}
}

func (a *App) acquireSample(ctx context.Context, hostID int64) (func(), error) {
	if hostID <= 0 {
		return func() {}, ctx.Err()
	}
	s := &a.sampleSlots
	s.mu.Lock()
	if s.active == nil {
		s.active = make(map[int64]bool)
		s.changed = make(chan struct{})
	}
	for s.active[hostID] || len(s.active) >= fleetParallelism {
		changed := s.changed
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
		s.mu.Lock()
	}
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	s.active[hostID] = true
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.active, hostID)
		close(s.changed)
		s.changed = make(chan struct{})
		s.mu.Unlock()
	}, nil
}

type fleetRun struct {
	fleetExecution
	items   []*fleetRunItem
	started atomic.Bool
}

type fleetExecution struct {
	sources   *fleetSources
	expires   time.Time
	timeout   time.Duration
	remaining int
}

type fleetRunItem struct {
	result                ai.FleetResult
	step                  ai.FleetStep
	prior                 ai.FleetResult
	operationID           string
	script                *sshproxy.ScriptPlan
	confirmation          string
	authorized, confirmed bool
}

func retryableFleetStatus(status string) bool {
	switch status {
	case "failed", "timeout", "unknown", "expired", "cancelled", "unavailable", "budget":
		return true
	}
	return false
}

// A single-item retry gets a new version, but its condition belongs to the
// original plan, even on subsequent retries. A result from another version
// cannot satisfy the original dependency.
func fleetRetryDependency(previous []ai.FleetResult, retry ai.FleetResult, step ai.FleetStep, plan ai.FleetPlan) ai.FleetResult {
	if step.After == 0 {
		return ai.FleetResult{}
	}
	for _, p := range previous {
		if p.TaskID == retry.TaskID && p.Host == retry.Host && p.Version == retry.SourceVersion &&
			p.Step == step.After && p.Check == plan.Steps[step.After-1].Check {
			return p
		}
	}
	return ai.FleetResult{}
}

// prepareFleetRun performs no dialing. It may run off the UI thread using the
// immutable task inputs, and returns fresh, individually unchecked choices.
func (a *App) prepareFleetRun(ctx context.Context, taskID string, version int, targets []fleetTarget, revision int64, plan ai.FleetPlan, previous []ai.FleetResult, retryID string) (*fleetRun, error) {
	run := &fleetRun{fleetExecution: fleetExecution{
		sources: newFleetSources(slices.Clone(targets), revision), expires: time.Now().Add(time.Minute), timeout: 30 * time.Second, remaining: fleetOutputLimit,
	}}
	if taskID == "" || version < 1 {
		return nil, sshproxy.ErrDiagnosticInvalid
	}
	aliases := make([]string, 0, len(targets))
	byAlias := make(map[string]fleetTarget, len(targets))
	seen := make(map[int64]bool, len(targets))
	for _, t := range targets {
		if t.alias == "" || seen[t.host.ID] || byAlias[t.alias].host.ID != 0 {
			return nil, sshproxy.ErrDiagnosticInvalid
		}
		aliases = append(aliases, t.alias)
		byAlias[t.alias] = t
		seen[t.host.ID] = true
	}
	if err := ai.ValidateFleetPlan(plan, aliases); err != nil {
		return nil, err
	}
	if err := a.verifyFleetSources(ctx, run.sources); err != nil {
		return nil, err
	}

	type key struct{ host, check string }
	latest := make(map[key]ai.FleetResult)
	var retry ai.FleetResult
	for _, result := range previous {
		if result.TaskID != taskID || result.Version >= version {
			return nil, sshproxy.ErrDiagnosticInvalid
		}
		if result.Version == 0 {
			continue
		}
		run.remaining = max(0, run.remaining-len(result.Output))
		k := key{result.Host, result.Check}
		if latest[k].Version < result.Version {
			latest[k] = result
		}
		if result.ID == retryID {
			retry = result
		}
	}
	if retryID != "" {
		if retry.SourceVersion == 0 {
			retry.SourceVersion = retry.Version
		}
		if !retryableFleetStatus(retry.Status) || latest[key{retry.Host, retry.Check}].ID != retryID || retry.SourceVersion < 1 || retry.SourceVersion > retry.Version {
			return nil, sshproxy.ErrDiagnosticInvalid
		}
	}
	for i, step := range plan.Steps {
		for _, alias := range step.Hosts {
			if retryID != "" && (alias != retry.Host || i+1 != retry.Step || step.Check != retry.Check) {
				continue
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			target := byAlias[alias]
			item := &fleetRunItem{
				result: ai.FleetResult{TaskID: taskID, ID: fmt.Sprintf("E%d", len(previous)+len(run.items)+1), Host: alias, Check: step.Check, Step: i + 1,
					Attempt: latest[key{alias, step.Check}].Attempt + 1, Version: version, SourceVersion: version},
				operationID: rand.Text(), step: step,
			}
			item.step.Hosts = []string{alias}
			if retryID != "" {
				item.result.SourceVersion = retry.SourceVersion
				item.prior = fleetRetryDependency(previous, retry, step, plan)
			}
			run.items = append(run.items, item)
			if !supportsBackground(target.host) {
				item.result.Status = "unavailable"
				continue
			}
			script, err := sshproxy.PrepareDiagnostic(ctx, a.store, a.vault, target.host, step.Check)
			switch {
			case err == nil:
				item.script, item.confirmation = script, script.Confirmation()
			case errors.Is(err, sshproxy.ErrSnippetBlocked):
				item.result.Status = "blocked"
			case errors.Is(err, sshproxy.ErrDiagnosticUnavailable):
				item.result.Status = "unavailable"
			case errors.Is(err, sshproxy.ErrDiagnosticInvalid):
				return nil, err
			default:
				item.result.Status = "failed"
			}
		}
	}
	if len(run.items) == 0 {
		return nil, sshproxy.ErrDiagnosticInvalid
	}
	if err := a.verifyFleetSources(ctx, run.sources); err != nil {
		return nil, err
	}
	return run, nil
}

type fleetHostQueue struct {
	target    fleetTarget
	cfg       sshproxy.BridgeConfig
	items     []fleetRunItem
	completed map[int]ai.FleetResult
}

// startFleetRun snapshots all choices on the UI thread. One buffered result
// slot per attempt lets teardown finish even after the view stops polling.
func (a *App) startFleetRun(ctx context.Context, run *fleetRun) (<-chan ai.FleetResult, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if run == nil || !run.started.CompareAndSwap(false, true) {
		return nil, sshproxy.ErrDiagnosticInvalid
	}
	hosts := make(map[string]*fleetHostQueue, len(run.sources.targets))
	for _, target := range run.sources.targets {
		if !a.fleetAttemptCurrent(&target) {
			return nil, sshproxy.ErrDiagnosticInvalid
		}
		q := &fleetHostQueue{target: target, completed: make(map[int]ai.FleetResult)}
		q.cfg = a.backgroundConfig(&q.target.host)
		hosts[target.alias] = q
	}
	var queues []*fleetHostQueue
	for _, item := range run.items {
		q := hosts[item.result.Host]
		if q == nil {
			return nil, sshproxy.ErrDiagnosticInvalid
		}
		if len(q.items) == 0 {
			queues = append(queues, q)
		}
		q.items = append(q.items, *item)
	}
	execution := run.fleetExecution
	results := make(chan ai.FleetResult, len(run.items))
	a.trackTeardown(func() {
		defer close(results)
		a.dispatchFleet(ctx, execution, queues, results)
	})
	return results, nil
}

// The coordinator owns the queue, the per-host evidence, and the remaining
// bytes. Reserve an output allowance before dispatch and return unused bytes
// on completion. A host cannot rejoin the queue while its item is in flight.
func (a *App) dispatchFleet(parent context.Context, run fleetExecution, queues []*fleetHostQueue, results chan<- ai.FleetResult) {
	ctx, cancel := context.WithCancelCause(parent)
	// All queued cancellation records share one grace period. A locked audit
	// database must not add another second of shutdown delay for each host.
	auditCtx, stopAudit := context.WithCancel(context.WithoutCancel(parent))
	stopGrace := context.AfterFunc(ctx, func() { time.AfterFunc(time.Second, stopAudit) })
	checked := make(chan struct{})
	go func() {
		defer close(checked)
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := a.verifyFleetSources(ctx, run.sources); err != nil {
					cancel(err)
					return
				}
			}
		}
	}()
	defer func() { stopGrace(); stopAudit(); cancel(nil); <-checked }()
	type completion struct {
		queue  *fleetHostQueue
		unused int
		result ai.FleetResult
	}
	finished := make(chan completion, fleetParallelism)
	remaining, running := run.remaining, 0
	for len(queues) > 0 || running > 0 {
		for len(queues) > 0 && running < fleetParallelism && (remaining > 0 || running == 0) {
			q := queues[0]
			queues = queues[1:]
			item := q.items[0]
			q.items = q.items[1:]
			if item.step.After > 0 && item.prior.ID == "" {
				item.prior = q.completed[item.step.After]
			}
			allowance := min(remaining, fleetItemLimit)
			remaining -= allowance
			running++
			go func() {
				result := a.executeFleetItem(ctx, auditCtx, run, q, item, allowance)
				// A split UTF-8 rune can leave a truncated string a few bytes short.
				// Its reservation is still exhausted.
				unused := 0
				if !result.Truncated {
					unused = allowance - len(result.Output)
				}
				finished <- completion{q, unused, result}
			}()
		}
		done := <-finished
		running--
		remaining += done.unused
		q := done.queue
		q.completed[done.result.Step] = done.result
		if len(q.items) > 0 {
			queues = append(queues, q)
		}
		results <- done.result
	}
}

func (a *App) executeFleetItem(parent, auditCtx context.Context, run fleetExecution, queue *fleetHostQueue, item fleetRunItem, allowance int) ai.FleetResult {
	result := item.result
	target := queue.target
	ctx, cancel := context.WithTimeout(parent, run.timeout)
	defer cancel()
	validate := func(ctx context.Context) error { return a.verifyFleetSources(ctx, run.sources) }
	switch {
	case parent.Err() != nil:
		result.Status = "cancelled"
		if !errors.Is(context.Cause(parent), context.Canceled) {
			result.Status = "invalid"
		}
	case result.Status != "": // An unavailable or blocked item cannot be approved.
	case !item.authorized || item.confirmation != "" && !item.confirmed:
		result.Status = "unauthorized"
	case !time.Now().Before(run.expires):
		result.Status = "expired"
	case allowance <= 0:
		result.Status = "budget"
	case item.script == nil:
		result.Status = "invalid"
	default:
		result.Status = ai.FleetEligible(item.step, item.prior)
	}
	if result.Status == "" {
		release, err := a.acquireSample(ctx, target.host.ID)
		if err == nil {
			defer release()
		}
	}
	if result.Status == "" && validate(ctx) != nil {
		result.Status = "invalid"
		if errors.Is(context.Cause(ctx), context.Canceled) {
			result.Status = "cancelled"
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			result.Status = "timeout"
		}
	}
	if result.Status != "" {
		auditCtx, stop := context.WithTimeout(auditCtx, time.Second)
		defer stop()
		err := a.store.RecordDiagnosticSkip(auditCtx, target.host, result.TaskID, item.operationID, result.Check, result.Step, result.Attempt, result.Version, result.Status)
		result.AuditError = err != nil
	} else {
		approval := sshproxy.DiagnosticApproval{
			TaskID: result.TaskID, OperationID: item.operationID, Step: result.Step, Attempt: result.Attempt, Version: result.Version,
			Expires: run.expires, Confirmed: item.confirmation != "" && item.confirmed, Validate: validate, MaxOutputBytes: allowance,
		}
		response := item.script.RunDiagnostic(ctx, queue.cfg, target.live, approval)
		result.Status, result.AuditError, result.Truncated = response.Status, response.AuditError, response.Truncated
		if ctx.Err() == nil {
			result.Output = response.Output
		} else if result.Status == "success" {
			result.Status = "unknown"
		}
	}
	result.At = time.Now()
	return result
}
