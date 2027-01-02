package desktopui

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"
)

type repairPhase int

const (
	repairIntent repairPhase = iota
	repairSettings
	repairPreparing
	repairReview
	repairRunning
	repairResult
	repairHistory
)

// The editable form belongs to the UI. A reviewed plan is a separate immutable
// snapshot, including the intended version and acceptance criteria.
type remediationForm struct {
	file, backupDir, service, mainConfig, action    string
	logPath, route, upstream, window, minimum, port string
	checkTraffic                                    bool
}

func (f remediationForm) traffic() (sshproxy.TrafficScope, error) {
	if !f.checkTraffic {
		return sshproxy.TrafficScope{}, nil
	}
	seconds, err := strconv.Atoi(f.window)
	if err != nil || seconds < 1 || seconds > 300 {
		return sshproxy.TrafficScope{}, errRepairTraffic
	}
	count, _ := strconv.Atoi(f.minimum)
	port, _ := strconv.Atoi(f.port)
	scope := sshproxy.TrafficScope{Path: f.logPath, Route: f.route, Service: f.upstream, Port: port, Window: time.Duration(seconds) * time.Second, MinRequests: count}
	if !scope.Valid() {
		return sshproxy.TrafficScope{}, errRepairTraffic
	}
	return scope, nil
}

type remediationSession struct {
	id                        string
	source                    *fleetSources
	phase                     repairPhase
	form                      remediationForm
	oldPort, livePort         int
	evidence, configRevision  string
	editor                    *remoteTextEditor // retained while the sidebar owns the draft
	version                   int
	plan                      *remediationPlan
	approved                  []bool
	diff                      *sftpAIDiff
	job                       *remediationJob
	guard                     *remediationGuard
	current, err              string
	results                   []remediationResult
	observations              []ai.MemoryCheck
	saved                     store.RemediationAudit
	records                   []store.RemediationAudit
	manual, discard, stopping bool
	expanded                  string
	goalDigest                string
	goalForm                  remediationForm
	nextCheck                 time.Time
}

type remediationPlan struct {
	ai.RemediationPlan
	requested         remediationForm
	form              remediationForm
	traffic           sshproxy.TrafficScope
	base, main        *sshproxy.RemoteTextRevision
	publication       *sshproxy.RemediationFile
	original, content []byte
	editorVersion     uint64
	previousPort      int
	expires           time.Time
	prior             store.RemediationAudit
}

func (p *remediationPlan) clear() {
	if p != nil {
		clear(p.original)
		clear(p.content)
	}
}

func (r *remediationSession) invalidateReview() {
	if r.diff != nil {
		r.diff.clear()
		r.diff = nil
	}
	r.plan.clear()
	r.plan = nil
	r.approved = nil
	r.expanded = ""
	r.version++
}

func (p *SessionTab) closeRemediation() {
	if r := p.repair; r != nil {
		if r.job != nil {
			r.job.cancel()
		}
		if r.editor != nil {
			r.editor.release()
		}
		r.invalidateReview()
		*r = remediationSession{}
		p.repair = nil
	}
}

func (a *App) openRemediation(p *SessionTab) {
	if !a.canDiagnose(p) || a.hasBlockingModal(p) {
		return
	}
	if a.aiChat == nil {
		a.openAIChat(true)
	}
	d := a.aiChat
	if d == nil || d.pane != p || d.request != nil || !a.checkAIChat(d) {
		return
	}
	if p.repair == nil {
		if t := p.agent; t != nil && t.snapshot().phase == agentInvalid {
			return
		}
		source, err := a.bindAgent(p, d.settings)
		if err != nil {
			d.err = a.aiSourceError()
			return
		}
		r := &remediationSession{id: rand.Text(), source: source, phase: repairSettings, form: remediationForm{window: "60", minimum: "3"}}
		if t := p.agent; t != nil {
			s := t.snapshot()
			if s.phase != agentFinished && s.phase != agentClarify && s.phase != agentPaused {
				return
			}
			if t.sources.live[0].live != source.live[0].live || t.settings.Revision != d.settings.Revision {
				return
			}
			if t.sources.memory != nil || len(t.sources.comparisons) > 0 {
				if !a.memoryCurrent(p, t.sources) || !s.mayReviewChange(t.english) {
					d.err = a.tr("请先核对本次排查证据。", "Check the current evidence first.")
					return
				}
				r.source = t.sources
			}
			r.observations = memoryChecks(s.steps)
			// A second review of the same diagnosis needs its own replay domain.
			r.id = t.id + "." + rand.Text()
			if mismatch := agentPortMismatch(s.steps, t.english); mismatch != "" {
				r.evidence = mismatch
				r.phase = repairIntent
				r.form.file = s.plan.scope.ConfigPath
				r.form.logPath = s.plan.scope.LogPath
				r.form.upstream = s.plan.scope.Service
				r.form.mainConfig = "/etc/nginx/nginx.conf"
				if path.Base(r.form.file) == "nginx.conf" {
					r.form.mainConfig = r.form.file
				}
				r.form.service = "nginx"
				r.form.action = "reload"
				r.form.checkTraffic = true
				for _, e := range s.steps {
					if !e.complete() {
						continue
					}
					switch e.name {
					case "config":
						r.oldPort = int(e.facts["config_port"])
						if prefix, ok := strings.CutPrefix(e.output, "revision="); ok {
							r.configRevision, _, _ = strings.Cut(prefix, " ")
						}
					case "service":
						r.livePort = int(e.facts["listen_port"])
					}
				}
			}
			if s.phase != agentFinished {
				t.stop(false)
			}
		}
		p.repair = r
	}
	d.diagnose, d.remediate = true, true
	d.review = nil
	d.preview, d.err = "", ""
	a.touchActivity()
}

func (a *App) chooseRemediationPort(p *SessionTab, port int) {
	r := p.repair
	if r == nil || r.phase != repairIntent || !a.repairCurrent(p, r) || port < 1 || port > 65535 || port != r.livePort && port != r.oldPort {
		return
	}
	r.invalidateReview()
	r.form.port = strconv.Itoa(port)
	r.phase = repairSettings
	r.err = ""
}

func (a *App) repairCurrent(p *SessionTab, r *remediationSession) bool {
	return r != nil && p.repair == r && a.canDiagnose(p) && !a.hasBlockingModal(p) && r.source != nil &&
		p.conn == r.source.live[0].conn && p.dialAttempt == r.source.live[0].attempt && a.fleetAttemptCurrent(r.source.live[0])
}

func (r *remediationSession) applicationIntent() bool {
	return r.oldPort != 0 && r.form.port == strconv.Itoa(r.oldPort) && r.saved.OperationID == ""
}

var (
	errRepairTraffic    = errors.New("invalid traffic verification scope")
	errRepairExpired    = errors.New("approval expired")
	errRepairDraft      = errors.New("no applicable file changes")
	errRepairAudit      = errors.New("operation audit failed")
	errRepairDependency = errors.New("missing service or check prerequisite")
	errRepairVersion    = errors.New("target version changed")
	errRepairBusy       = errors.New("another operation is active on this target")
)

func (a *App) repairError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, sshproxy.ErrRemediationPublished):
		return a.tr("远端已替换，发布后核对未完成。请从变更记录核对。", "File replaced. Inspect the incomplete post-check in History.")
	case repairOutcome(err) == "unknown":
		return a.tr("结果未知，请在变更记录中核对。", "Unknown outcome. Inspect the operation in History.")
	case errors.Is(err, errRepairTraffic):
		return a.tr("请核对日志绝对路径、业务路由、端口、时长和样本数。", "Check the log path, route, port, window and sample count.")
	case errors.Is(err, errRepairExpired):
		return a.tr("审批已过期，请重新核对。", "Approval expired. Review again.")
	case errors.Is(err, errRepairDraft):
		return a.tr("没有可发布的修改。请在编辑器中核对草稿。", "No changes to publish. Review the editor draft.")
	case errors.Is(err, errRepairDependency):
		return a.tr("请核对实际主配置、直接引用的文件和服务。", "Verify the service, main config and its direct include.")
	case errors.Is(err, errRepairAudit):
		return a.tr("审计未完成，请先核对操作记录。", "Audit incomplete. Check the operation record.")
	case errors.Is(err, store.ErrRemediationUnresolved):
		return a.tr("上次操作结果未知，请先核对记录。", "Check the unresolved operation before proceeding.")
	case errors.Is(err, errRepairBusy), errors.Is(err, sshproxy.ErrSFTPBusy):
		return a.tr("此目标正在处理另一项操作。", "Another operation is active on this target.")
	case errors.Is(err, sshproxy.ErrRemoteTextChanged), errors.Is(err, errRepairVersion):
		return a.tr("版本或权限已变化，请重新比较。", "Version or permissions changed. Compare again.")
	case errors.Is(err, ai.ErrRemediationPlan):
		return a.tr("请检查操作、目标路径与恢复条件。", "Check actions, target path and recovery requirements.")
	case errors.Is(err, context.Canceled):
		return a.tr("已停止", "Stopped")
	case errors.Is(err, context.DeadlineExceeded):
		return a.tr("操作超时，请核对当前状态。", "Timed out. Check current state.")
	case errors.Is(err, sshproxy.ErrDiagnosticInvalid), errors.Is(err, store.ErrAISettingsChanged):
		return a.aiSourceError()
	default:
		return a.tr("请核对访问权限、文件版本和备份目录。", "Check access, file version and backup directory.")
	}
}

// The preflight owns its buffers until it publishes an immutable review to the UI.
func (a *App) prepareRemediation(p *SessionTab) {
	r := p.repair
	if r == nil || r.applicationIntent() {
		return
	}
	if guidance := a.manualRepair(r.form.action); guidance != "" {
		r.err = guidance
		return
	}
	kind := "save"
	if r.manual || r.saved.OperationID != "" {
		kind = "inspect"
	}
	a.prepareRepairPlan(p, kind, store.RemediationAudit{})
}

func (a *App) prepareRollback(p *SessionTab, previous store.RemediationAudit) {
	a.prepareRepairPlan(p, "rollback", previous)
}

func (a *App) prepareRepairPlan(p *SessionTab, kind string, previous store.RemediationAudit) {
	r := p.repair
	if !a.repairCurrent(p, r) || r.job != nil || r.phase == repairIntent || r.phase == repairRunning || r.phase == repairReview || r.applicationIntent() {
		return
	}
	if (kind == "continue" || kind == "restart") && (!r.canResume() || r.form != r.goalForm || kind == "restart" && !r.reloadFailed()) {
		r.err = a.repairError(errRepairVersion)
		return
	}
	if kind == "save" && (r.manual || r.saved.OperationID != "") {
		return
	}
	r.invalidateReview()
	r.err = ""
	plan := &remediationPlan{RemediationPlan: ai.RemediationPlan{Version: r.version}, prior: previous, form: r.form, requested: r.form, previousPort: r.oldPort}
	if previous.OperationID != "" {
		plan.form = recordForm(previous, r.form)
		if kind == "rollback" {
			plan.previousPort = previous.Port
			plan.form.port = strconv.Itoa(previous.PreviousPort)
			plan.form.checkTraffic = plan.form.checkTraffic && previous.PreviousPort > 0
		}
	}
	if kind == "save" && r.editor != nil {
		if r.editor.needsReopen || r.editor.path != plan.form.file || r.editor.size() > sshproxy.MaxRemoteTextBytes || r.editor.ctx.Err() != nil {
			r.err = a.repairError(errRepairVersion)
			return
		}
		plan.editorVersion = r.editor.content.Version()
		plan.base = r.editor.revision
		var buf bytes.Buffer
		if _, err := r.editor.content.WriteTo(&buf); err != nil {
			r.err = a.repairError(err)
			return
		}
		plan.content = buf.Bytes()
		if r.evidence != "" {
			reverse, err := sshproxy.RemediationUpstream(plan.content, r.form.upstream, r.livePort, r.oldPort)
			clear(reverse)
			if err != nil {
				plan.clear()
				r.err = a.repairError(errRepairVersion)
				return
			}
		}
	}
	if kind == "inspect" {
		plan.form.action = ""
		if plan.form.service != "" {
			plan.form.action = "status"
		}
	}
	if kind == "save" && plan.form.action == "" {
		plan.form.service, plan.form.mainConfig = "", ""
		plan.form.checkTraffic = false
	}
	if kind == "cleanup" {
		plan.form.action = ""
		plan.form.checkTraffic = false
	}
	if kind == "continue" || kind == "restart" {
		if kind == "restart" {
			plan.form.action = "restart"
		}
		kind = ""
		plan.prior = r.saved
	}
	if kind == "save" && plan.base == nil && (r.oldPort == 0 || plan.form.port != strconv.Itoa(r.livePort)) {
		r.err = a.repairError(errRepairDraft)
		return
	}
	if kind == "save" && r.configRevision != "" {
		plan.Before = r.configRevision
	}
	if kind == "save" && r.evidence != "" && (plan.form.port != strconv.Itoa(r.livePort) || p.agent == nil || plan.form.upstream != p.agent.snapshot().plan.scope.Service) {
		plan.clear()
		r.err = a.repairError(errRepairVersion)
		return
	}
	if kind == "" {
		plan.After = r.goalDigest
	}
	if kind == "inspect" && r.saved.OperationID != "" && !r.manual && previous.OperationID == "" {
		plan.After = r.goalDigest
	}
	previousPhase := r.phase
	r.phase = repairPreparing
	job := a.newRepairJob(p, r, 30*time.Second)
	a.trackTeardown(func() {
		err := job.prepare(plan, kind)
		if err == nil {
			err = job.ctx.Err()
		}
		job.complete(func() {
			if err != nil {
				plan.clear()
				r.phase = previousPhase
				r.err = a.repairError(err)
				return
			}
			r.plan = plan
			r.discard = false
			r.approved = make([]bool, len(plan.Steps))
			if plan.publication != nil {
				r.diff = newSFTPAIDiff(string(plan.original), string(plan.content))
				r.diff.view.Annotations = nil
			}
			r.phase = repairReview
		}, plan.clear)
	})
}

func recordForm(saved store.RemediationAudit, base remediationForm) remediationForm {
	f := remediationForm{file: saved.Path, mainConfig: saved.ConfigPath, service: saved.Service, logPath: saved.LogPath, upstream: saved.Upstream, route: saved.Route,
		backupDir: path.Dir(saved.BackupPath), port: strconv.Itoa(saved.Port), window: strconv.Itoa(saved.WindowSeconds), minimum: strconv.Itoa(saved.MinRequests), checkTraffic: saved.WindowSeconds > 0}
	if f.mainConfig != "" && f.service != "" {
		f.action = "reload"
	}
	if base.file == saved.Path && base.backupDir != "" {
		f.backupDir = base.backupDir
	}
	return f
}

func (j *remediationJob) prepare(plan *remediationPlan, kind string) error {
	f := plan.form
	plan.Service, plan.MainConfig, plan.Path = f.service, f.mainConfig, f.file
	if err := j.validate(); err != nil {
		return err
	}
	if plan.prior.OperationID != "" {
		records, err := j.app.store.ListRemediations(j.ctx, j.target.host.ID)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(records, func(row store.RemediationAudit) bool { return sameRepairRecord(row, plan.prior) }) {
			return errRepairVersion
		}
		if kind == "rollback" && (plan.prior.Status != "success" || (plan.prior.Kind != "save" && plan.prior.Kind != "rollback")) {
			return errRepairVersion
		}
		if kind == "cleanup" && (plan.prior.Status == "pending" || plan.prior.Status == "unknown" || plan.prior.Kind != "save" && plan.prior.Kind != "rollback") {
			return errRepairVersion
		}
		if kind == "" && (plan.prior.Status != "success" || plan.prior.Path != plan.Path || plan.prior.ConfigPath != plan.MainConfig || plan.prior.Service != plan.Service) {
			return errRepairVersion
		}
	} else if kind == "rollback" || kind == "cleanup" {
		return errRepairVersion
	}
	traffic, err := f.traffic()
	if err != nil {
		return err
	}
	plan.traffic = traffic
	if kind == "cleanup" {
		plan.Backup, plan.Before = plan.prior.BackupPath, plan.prior.BeforeDigest
		data, err := j.target.live.ReadRemediationBackup(j.ctx, plan.Backup, plan.Before)
		clear(data)
		if err != nil {
			return err
		}
	} else {
		if err := j.prepareFile(plan, kind); err != nil {
			return err
		}
	}
	if err := plan.Build(kind, f.action, f.checkTraffic); err != nil {
		return err
	}
	if err := j.validate(); err != nil {
		return err
	}
	plan.expires = time.Now().Add(agentLifetime)
	return nil
}

func sameRepairRecord(a, b store.RemediationAudit) bool {
	a.StartedAt, b.StartedAt = time.Time{}, time.Time{}
	a.FinishedAt, b.FinishedAt = time.Time{}, time.Time{}
	return a == b
}

func (j *remediationJob) prepareFile(plan *remediationPlan, kind string) error {
	live := j.target.live
	raw, base, err := live.OpenRemediationText(j.ctx, plan.Path)
	if err != nil {
		return err
	}
	plan.original = raw
	if plan.base != nil && (plan.base.Digest() != base.Digest() || live.CheckRemediationFile(j.ctx, plan.base) != nil) {
		return errRepairVersion
	}
	if plan.Before != "" && !strings.HasPrefix(base.Digest(), plan.Before) || plan.After != "" && plan.After != base.Digest() {
		return errRepairVersion
	}
	plan.base = base
	plan.Before, plan.After = base.Digest(), base.Digest()
	f := plan.form
	var mainData []byte
	if f.action == "validate" || f.action == "reload" || f.action == "restart" {
		if f.mainConfig != plan.Path {
			if err := j.validate(); err != nil {
				return err
			}
			var main *sshproxy.RemoteTextRevision
			mainData, main, err = live.OpenRemediationText(j.ctx, f.mainConfig)
			if err != nil {
				return err
			}
			defer clear(mainData)
			if !sshproxy.RemediationIncludes(mainData, plan.Path) {
				return errRepairDependency
			}
			plan.main = main
		}
	}
	if err := j.validate(); err != nil {
		return err
	}
	switch kind {
	case "save":
		if plan.editorVersion == 0 && plan.previousPort != 0 {
			port, _ := strconv.Atoi(f.port)
			plan.content, err = sshproxy.RemediationUpstream(raw, f.upstream, plan.previousPort, port)
			if err != nil {
				return err
			}
		}
		if bytes.Equal(plan.content, raw) {
			return errRepairDraft
		}
		plan.publication, err = live.PrepareRemediationFile(j.ctx, base, f.backupDir)
	case "rollback":
		old := plan.prior
		if !matchesPublishedFile(base, old) {
			return errRepairVersion
		}
		plan.content, err = live.ReadRemediationBackup(j.ctx, old.BackupPath, old.BeforeDigest)
		if err != nil {
			return err
		}
		plan.publication, err = live.PrepareRemediationRollback(j.ctx, base, f.backupDir, old.BackupPath, old.BeforeDigest)
	case "":
		if !matchesPublishedFile(base, plan.prior) {
			return errRepairVersion
		}
		// Resuming a release requires a still usable recovery point.
		original, err := live.ReadRemediationBackup(j.ctx, plan.prior.BackupPath, plan.prior.BeforeDigest)
		clear(original)
		if err != nil {
			return errRepairVersion
		}
	}
	if err != nil {
		return err
	}
	if plan.publication != nil {
		plan.Backup = plan.publication.BackupPath()
		if backupIncluded(plan.content, plan.Backup, plan.Path) || backupIncluded(raw, plan.Backup, plan.Path) || backupIncluded(mainData, plan.Backup, plan.MainConfig) {
			return errRepairDependency
		}
		plan.After = fmt.Sprintf("%x", sha256.Sum256(plan.content))
	}
	return nil
}

func backupIncluded(config []byte, backup, source string) bool {
	for line := range strings.SplitSeq(string(config), "\n") {
		directive, _, _ := strings.Cut(line, "#")
		fields := strings.Fields(directive)
		if len(fields) != 2 || fields[0] != "include" {
			continue
		}
		pattern := strings.Trim(strings.TrimSuffix(fields[1], ";"), "\"'")
		if !path.IsAbs(pattern) {
			pattern = path.Join(path.Dir(source), pattern)
		}
		if matches, _ := path.Match(pattern, backup); matches {
			return true
		}
	}
	return false
}

func matchesPublishedFile(revision *sshproxy.RemoteTextRevision, record store.RemediationAudit) bool {
	mode, uid, gid := revision.Metadata()
	return revision.Path() == record.Path && revision.Digest() == record.AfterDigest && uint32(mode.Perm()) == record.Mode && uid == record.UID && gid == record.GID
}
