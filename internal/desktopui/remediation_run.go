package desktopui

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"sync"
	"time"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"
)

type remediationResult struct {
	kind, status, detail string
	record               store.RemediationAudit
	traffic              sshproxy.TrafficResult
}

type remediationGuard struct {
	command, rule string
	choice        chan bool
}

// Worker inputs are captured on the UI thread. Only dispatch callbacks read
// the mutable pane and session. Stopping a job never waits for a UI callback.
type remediationJob struct {
	app    *App
	pane   *SessionTab
	owner  *remediationSession
	source *fleetSources
	target *fleetTarget
	taskID string
	cfg    sshproxy.BridgeConfig
	ctx    context.Context
	cancel context.CancelFunc
}

func (a *App) newRepairJob(p *SessionTab, r *remediationSession, timeout time.Duration) *remediationJob {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	target := r.source.live[0]
	job := &remediationJob{app: a, pane: p, owner: r, source: r.source, target: target, taskID: r.id,
		cfg: a.backgroundConfig(&target.host), ctx: ctx, cancel: cancel}
	r.job = job
	r.stopping = false
	a.touchActivity()
	return job
}

func (j *remediationJob) validate() error {
	return j.app.verifyFleetSources(j.ctx, j.source)
}

func (j *remediationJob) current() bool {
	if j.app.unlockEpoch.Load() != j.target.epoch || j.pane.repair != j.owner || j.owner.job != j || !j.app.fleetAttemptCurrent(j.target) {
		return false
	}
	if j.source.memory != nil && j.app.verifyFleetSources(context.Background(), j.source) != nil {
		j.app.invalidateMemory(j.target.host.ID)
		return false
	}
	return true
}

func (j *remediationJob) complete(fn, discard func()) {
	defer j.cancel()
	if j.app.unlockEpoch.Load() != j.target.epoch {
		if discard != nil {
			discard()
		}
		return
	}
	j.app.runUI(func() {
		if !j.current() {
			if discard != nil {
				discard()
			}
			return
		}
		r := j.owner
		r.job, r.guard, r.current = nil, nil, ""
		r.stopping = false
		fn()
	})
}

func (j *remediationJob) report(kind string, result *remediationResult) {
	j.app.runUIEpoch(j.target.epoch, func() {
		if !j.current() {
			return
		}
		j.owner.current = kind
		if result != nil {
			j.owner.results = append(j.owner.results, *result)
		}
	})
}

// A guard prompt is scoped to one command. It never borrows an approval from
// another step, and an expired prompt cannot resurrect a cancelled job.
func (j *remediationJob) confirm(ctx context.Context, command, rule string) bool {
	request := &remediationGuard{command: command, rule: rule, choice: make(chan bool, 1)}
	j.app.runUIEpoch(j.target.epoch, func() {
		if j.current() && ctx.Err() == nil {
			j.owner.guard = request
		}
	})
	select {
	case <-ctx.Done():
		return false
	case allow := <-request.choice:
		return allow && ctx.Err() == nil
	}
}

func (a *App) confirmRemediation(p *SessionTab, r *remediationSession, g *remediationGuard, allow bool) {
	if !a.repairCurrent(p, r) || r.job == nil || r.guard != g || g == nil || r.job.ctx.Err() != nil {
		return
	}
	r.guard = nil
	g.choice <- allow
	a.touchActivity()
}

// Serialize entire plans per server, including their checks between writes.
// Manual transfers are separately coordinated at the file publication layer.
var executingRepairs sync.Map

func (a *App) approveRemediation(p *SessionTab) {
	r := p.repair
	if !a.repairCurrent(p, r) || r.phase != repairReview || r.plan == nil || r.job != nil {
		return
	}
	plan := r.plan
	if plan.Version != r.version || plan.requested != r.form || !time.Now().Before(plan.expires) {
		r.err = a.repairError(errRepairExpired)
		return
	}
	if r.editor != nil && plan.publication != nil && plan.Steps[0].Kind == "save" && (r.editor.content.Version() != plan.editorVersion || r.editor.revision == nil || r.editor.revision.Digest() != plan.Before) {
		r.err = a.repairError(errRepairVersion)
		return
	}
	n := plan.Prefix(r.approved)
	if n == 0 || slices.Contains(r.approved[n:], true) {
		r.err = a.tr("请先批准所选操作的前置步骤。", "Approve the prerequisites first.")
		return
	}
	target := r.source.live[0]
	server := target.host.KnownHostFP
	if _, loaded := executingRepairs.LoadOrStore(server, true); loaded {
		r.err = a.repairError(errRepairBusy)
		return
	}
	run := *plan
	run.original = nil
	run.content = bytes.Clone(plan.content)
	run.Steps = slices.Clone(plan.Steps[:n])
	job := a.newRepairJob(p, r, time.Until(plan.expires))
	r.phase, r.err = repairRunning, ""
	r.records = nil
	r.invalidateReview()
	a.trackTeardown(func() {
		defer executingRepairs.Delete(server)
		defer run.clear()
		results, err := job.execute(&run)
		job.complete(func() {
			r.err = a.repairError(err)
			r.phase = repairResult
			for _, result := range results {
				if result.status == "success" && (result.kind == "save" || result.kind == "rollback") {
					r.saved = result.record
					r.goalDigest = result.record.AfterDigest
					r.goalForm = run.form
					r.form = run.form
					if r.editor != nil {
						r.editor.release()
						r.editor = nil
					}
					a.agentFileChanged(p, run.Path)
				}
				if result.status == "success" && result.kind == "cleanup" && result.record.BackupPath == r.saved.BackupPath {
					r.saved = store.RemediationAudit{}
					r.manual = true
				}
			}
			if err == nil && len(results) == n && n < len(plan.Steps) && results[n-1].status == "success" {
				r.err = a.tr("已完成获批步骤，其余操作待审阅。", "Approved steps completed. Review the remaining actions.")
			}
		}, nil)
	})
}

type remediationExecution struct {
	*remediationJob
	plan     *remediationPlan
	revision *sshproxy.RemoteTextRevision
	baseline *sshproxy.TrafficCheck
	since    time.Time
}

func (j *remediationJob) execute(plan *remediationPlan) ([]remediationResult, error) {
	if err := plan.Validate(); err != nil {
		return nil, err
	}
	x := &remediationExecution{remediationJob: j, plan: plan, revision: plan.base}
	var results []remediationResult
	for i, step := range plan.Steps {
		if err := j.validate(); err != nil {
			return results, err
		}
		j.report(step.Kind, nil)
		record := x.audit(i+1, step.Kind)
		if err := j.app.store.BeginRemediation(j.ctx, j.target.host, record); err != nil {
			if errors.Is(err, store.ErrRemediationUnresolved) {
				return results, err
			}
			return results, errRepairAudit
		}
		ctx := sshproxy.WithRemediationAudit(j.ctx, record)
		result, err := x.runStep(ctx, record)
		result.kind = record.Kind
		if result.status == "" {
			result.status = repairOutcome(err)
		}
		record.Status = result.status
		result.record = record
		finish, cancel := context.WithTimeout(context.Background(), time.Second)
		auditErr := j.app.store.FinishRemediation(finish, record.OperationID, result.status)
		cancel()
		results = append(results, result)
		j.report("", &result)
		if auditErr != nil {
			return results, errRepairAudit
		}
		if err != nil || result.status != "success" {
			return results, err
		}
	}
	return results, nil
}

func (x *remediationExecution) audit(step int, kind string) store.RemediationAudit {
	plan := x.plan
	f := plan.form
	port, _ := strconv.Atoi(f.port)
	r := store.RemediationAudit{TaskID: x.taskID, HostID: x.target.host.ID, SessionID: x.target.sessionID, OperationID: rand.Text(), Step: step, Version: plan.Version, Kind: kind,
		Path: plan.Path, BackupPath: plan.Backup, BeforeDigest: plan.Before, AfterDigest: plan.After, Service: plan.Service, ConfigPath: plan.MainConfig,
		Port: port, PreviousPort: plan.previousPort, Upstream: f.upstream, LogPath: plan.traffic.Path, Route: plan.traffic.Route, WindowSeconds: int(plan.traffic.Window / time.Second), MinRequests: plan.traffic.MinRequests}
	if x.revision != nil {
		mode, uid, gid := x.revision.Metadata()
		r.Mode, r.UID, r.GID = uint32(mode.Perm()), uid, gid
	}
	return r
}

func repairOutcome(err error) string {
	var publish *sshproxy.UnknownPublicationError
	var mutation *sshproxy.UnknownMutationError
	switch {
	case err == nil:
		return "success"
	case errors.As(err, &publish), errors.As(err, &mutation), errors.Is(err, sshproxy.ErrRemediationPublished):
		return "unknown"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, sshproxy.ErrSnippetBlocked):
		return "blocked"
	case errors.Is(err, sshproxy.ErrDiagnosticUnavailable):
		return "unavailable"
	case errors.Is(err, sshproxy.ErrDiagnosticInvalid):
		return "invalid"
	default:
		return "failed"
	}
}

func (x *remediationExecution) checkFiles(ctx context.Context) error {
	if err := x.validate(); err != nil {
		return err
	}
	for _, revision := range []*sshproxy.RemoteTextRevision{x.revision, x.plan.main} {
		if revision != nil {
			if err := x.target.live.CheckRemediationFile(ctx, revision); err != nil {
				return err
			}
		}
	}
	return x.validate()
}

func (x *remediationExecution) runStep(ctx context.Context, record store.RemediationAudit) (remediationResult, error) {
	var result remediationResult
	live, plan := x.target.live, x.plan
	if err := x.checkFiles(ctx); err != nil {
		return result, err
	}
	switch record.Kind {
	case "save", "rollback":
		if plan.publication == nil || fmt.Sprintf("%x", sha256.Sum256(plan.content)) != plan.After {
			return result, errRepairVersion
		}
		revision, err := plan.publication.Publish(ctx, plan.content, x.validate)
		if err != nil {
			var cleanup *sshproxy.StagingCleanupError
			var unknown *sshproxy.UnknownPublicationError
			if errors.As(err, &cleanup) {
				result.detail = cleanup.Path
			}
			if errors.As(err, &unknown) {
				result.detail = unknown.Staging
			}
			return result, err
		}
		if revision == nil || revision.Digest() != plan.After {
			return result, sshproxy.ErrRemediationPublished
		}
		x.revision = revision
		return result, nil
	case "cleanup":
		return result, live.DeleteRemediationBackup(ctx, plan.Backup, plan.Before, x.validate)
	case "inspect":
		return x.inspect(ctx)
	case "verify":
		if x.baseline == nil {
			if err := x.startTraffic(ctx); err != nil {
				return result, err
			}
			x.since = time.Now()
		}
		observed, err := x.baseline.Verify(ctx, x.since, x.validate)
		result.traffic = observed
		result.status = observed.Status
		if err == nil {
			if check := x.checkFiles(ctx); check != nil {
				result.status = "unverified"
				err = check
			}
		}
		return result, err
	default:
		return x.runServiceStep(ctx, record)
	}
}

func (x *remediationExecution) startTraffic(ctx context.Context) error {
	var err error
	x.baseline, err = x.target.live.StartTrafficCheck(ctx, x.plan.traffic, x.validate)
	return err
}

func (x *remediationExecution) runServiceStep(ctx context.Context, record store.RemediationAudit) (remediationResult, error) {
	var result remediationResult
	plan := x.plan
	cmd, err := sshproxy.RemediationCommand(record.Kind, record.Service, record.ConfigPath)
	if err != nil {
		return result, err
	}
	script, err := sshproxy.PrepareRemediationCommand(ctx, x.app.store, x.app.vault, x.target.host, record.Kind, record.Service, record.ConfigPath)
	if err != nil {
		return result, err
	}
	if rule := script.Confirmation(); rule != "" && !x.confirm(ctx, cmd, rule) {
		return result, sshproxy.ErrSnippetBlocked
	}
	changesService := record.Kind == "reload" || record.Kind == "restart"
	if changesService && plan.Steps[len(plan.Steps)-1].Kind == "verify" {
		if err := x.startTraffic(ctx); err != nil {
			return result, err
		}
	}
	approval := sshproxy.DiagnosticApproval{TaskID: record.TaskID, Step: record.Step, Version: record.Version, OperationID: record.OperationID, SessionID: record.SessionID, Attempt: 1,
		Expires: plan.expires, Confirmed: script.Confirmation() != "", MaxOutputBytes: sshproxy.MaxDiagnosticOutputBytes, Validate: func(checkCtx context.Context) error {
			return x.checkFiles(sshproxy.WithRemediationAudit(checkCtx, record))
		}}
	var response sshproxy.DiagnosticResult
	err = x.target.live.WithRemediationFiles(x.revision, plan.main, func() error {
		response = script.RunRemediation(ctx, x.cfg, x.target.live, approval)
		return nil
	})
	if err != nil {
		return result, err
	}
	result.status = response.Status
	result.detail = response.Output
	if response.AuditError {
		return result, errRepairAudit
	}
	if changesService && response.Status == "success" {
		x.since = time.Now()
	}
	return result, nil
}

func (x *remediationExecution) inspect(ctx context.Context) (remediationResult, error) {
	var result remediationResult
	old := x.plan.prior
	if old.OperationID == "" {
		return result, nil
	}
	if old.Kind == "restart" || old.Kind == "reload" {
		// A live service does not prove that a particular command ran.
		result.detail = old.Status
		return result, nil
	}
	if old.Kind != "save" && old.Kind != "rollback" && old.Kind != "cleanup" {
		return result, nil
	}
	original, err := x.target.live.ReadRemediationBackup(ctx, old.BackupPath, old.BeforeDigest)
	clear(original)
	if err != nil && !(old.Kind == "cleanup" && errors.Is(err, fs.ErrNotExist)) {
		return result, err
	}
	outcome := ""
	before := old
	before.AfterDigest = old.BeforeDigest
	switch {
	case old.Kind == "cleanup" && errors.Is(err, fs.ErrNotExist):
		outcome = "success"
	case old.Kind == "cleanup":
		outcome = "failed"
	case matchesPublishedFile(x.revision, old):
		outcome = "success"
	case matchesPublishedFile(x.revision, before):
		outcome = "failed"
	}
	if outcome == "" {
		result.status = "unverified"
		return result, nil
	}
	if old.Status == "unknown" {
		if err := x.validate(); err != nil {
			return result, err
		}
		if err := x.app.store.ResolveRemediation(ctx, x.target.host, old.OperationID, outcome); err != nil {
			return result, errRepairAudit
		}
	}
	result.detail = outcome
	return result, nil
}
