package sshproxy

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/store"
)

// ObservationScope contains only the resource identifiers from local review.
// A zero Port accepts every upstream of the approved service and route.
type ObservationScope struct {
	Service, ConfigPath, LogPath, Route string
	Port                                int
}

// ObservationApproval covers one host, check and scheduled sample. From and
// Until delimit the HTTP event window. Expires limits the actual read.
type ObservationApproval struct {
	TaskID, OperationID, SessionID  string
	Version, Sample, MaxOutputBytes int
	From, Until, Expires            time.Time
	Confirmed                       bool
	Validate                        func(context.Context) error
	Previous                        *ObservationCursor
}

// Only validated counters, timestamps and a service version reach the caller.
type ObservationSample struct {
	Status, Reason, ServiceVersion, SourceID string
	At, From, Until, FirstError              time.Time
	Offset, EndOffset                        int64
	Bytes                                    int
	Facts                                    map[string]int64
	Err                                      error
	AuditError, Truncated                    bool
	Next                                     *ObservationCursor
}

// ObservationCursor carries no raw log, file or process text. Only successive
// samples of the original task and resource may share the opaque cursor.
type ObservationCursor struct {
	task, source, session string
	hostID                int64
	version, sample       int
	until                 time.Time
	stats                 ServerStats
	log                   trafficCursor
	anchorBytes           int
}

// The service may publish STATUS=version=1.2.3 via sd_notify. Never return
// arbitrary unit descriptions, environment variables or status messages.
const observationVersionCommand = `
if [ -n "$pid" ]; then
    systemctl show --no-pager -p StatusText -- "$unit" | awk '
        /^StatusText=version=v?[0-9]+\.[0-9]+\.[0-9]+([-+][A-Za-z0-9.-]+)?$/ {
            sub(/^StatusText=version=/, ""); print "Version=" $0
        }'
    current=$(show_unit) || exit 127
    [ "$current" = "$info" ] || exit 64
fi`

var serviceVersionPattern = regexp.MustCompile(`^v?[0-9]{1,9}\.[0-9]{1,9}\.[0-9]{1,9}([-+][A-Za-z0-9][A-Za-z0-9.-]{0,30})?$`)

func ValidObservationVersion(value string) bool {
	return len(value) <= 64 && serviceVersionPattern.MatchString(value)
}

func ObservationChecks(scope ObservationScope) ([]AgentCheck, error) {
	if scope.Service != "" && !agentServiceName.MatchString(scope.Service) ||
		(scope.ConfigPath != "" || scope.LogPath != "") && scope.Service == "" ||
		scope.LogPath == "" && (scope.Route != "" || scope.Port != 0) {
		return nil, ErrDiagnosticInvalid
	}
	checks := []AgentCheck{{Name: "resources", Description: "Linux CPU and memory utilization", Operation: linuxStatsCommand}}
	if scope.Service != "" {
		checks = append(checks, AgentCheck{Name: "service", Description: "systemd state, listener and reported version", Operation: agentServiceCommand(scope.Service) + observationVersionCommand})
	}
	if scope.ConfigPath != "" {
		if !validAgentPath(scope.ConfigPath) || scope.ConfigPath == "/" {
			return nil, ErrDiagnosticInvalid
		}
		checks = append(checks, AgentCheck{Name: "config", Description: "Nginx upstream port", Operation: fmt.Sprintf("SFTP READ %q (max %d B × 2) · %s", scope.ConfigPath, agentSnapshotBytes, scope.Service)})
	}
	if scope.LogPath != "" {
		if !validAgentPath(scope.LogPath) || scope.LogPath == "/" || !store.ValidRemediationRoute(scope.Route) || probeRoute(scope.Route) || scope.Port < 0 || scope.Port > 65535 {
			return nil, ErrDiagnosticInvalid
		}
		operation := fmt.Sprintf("SFTP READ %q (max %d B) · %s · %s", scope.LogPath, MaxDiagnosticOutputBytes, scope.Service, scope.Route)
		if scope.Port != 0 {
			operation += fmt.Sprintf(" · %d", scope.Port)
		}
		checks = append(checks, AgentCheck{Name: "http", Description: "Access log request, 5xx and 502 counts", Operation: operation})
	}
	return checks, nil
}

// PrepareObservation never dials. An observation plan cannot be submitted as
// an ordinary script, an interactive agent check or a static fleet plan.
func PrepareObservation(ctx context.Context, st *store.Store, vault *crypto.Vault, host store.Host, scope ObservationScope, check string) (*ScriptPlan, error) {
	checks, err := ObservationChecks(scope)
	if err != nil {
		return nil, err
	}
	for _, item := range checks {
		if item.Name != check {
			continue
		}
		var command string
		if check == "resources" || check == "service" {
			command = item.Operation
		}
		plan, err := prepareDiagnostic(ctx, st, vault, host, check, command, nil)
		if err != nil {
			return nil, err
		}
		plan.diagnostic.observation = &scope
		return plan, nil
	}
	return nil, ErrDiagnosticUnavailable
}

func observationFailure(failure DiagnosticResult) ObservationSample {
	return ObservationSample{Status: failure.Status, Reason: failure.Status, Truncated: failure.Truncated, Err: failure.Err, AuditError: failure.AuditError}
}

func (p *ScriptPlan) RunObservation(ctx context.Context, cfg BridgeConfig, live *LiveSession, approval ObservationApproval) (result ObservationSample) {
	if p == nil || p.diagnostic == nil || p.diagnostic.observation == nil || !p.used.CompareAndSwap(false, true) {
		return observationFailure(diagnosticFailure("invalid", ErrDiagnosticInvalid))
	}
	b := p.diagnostic
	audit := store.ObservationAudit{TaskID: approval.TaskID, OperationID: approval.OperationID, Version: approval.Version, Check: b.check, Sample: approval.Sample}
	if !audit.Valid() {
		return observationFailure(diagnosticFailure("invalid", ErrDiagnosticInvalid))
	}
	var started, override, submitted bool
	var owned *LiveSession
	defer func() {
		if result.At.IsZero() {
			result.At = time.Now()
		}
		result.From, result.Until = approval.From, approval.Until
		finish, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		var err error
		if started {
			err = b.store.FinishDiagnostic(finish, audit.OperationID, result.Status, result.Truncated)
		} else if !result.AuditError {
			err = b.store.RecordObservationSkip(finish, p.host, audit.TaskID, audit.OperationID, b.check, audit.Sample, audit.Version, result.Status)
		}
		if override && !submitted {
			err = errors.Join(err, b.store.RecordGuardOverrideSendFailure(finish, audit.OperationID+":guard"))
		}
		if owned != nil {
			err = errors.Join(err, owned.auditDisconnect(finish))
		}
		result.AuditError = result.AuditError || err != nil
		if result.AuditError || result.Status != "success" {
			result.Facts = nil
			result.ServiceVersion = ""
			result.FirstError = time.Time{}
			result.Next = nil
		}
	}()
	if cfg.Store != b.store || cfg.Vault != b.vault || cfg.Host == nil || !matchesDiagnosticSource(*cfg.Host, p.host) || cfg.EphemeralTrust != nil || len(cfg.EphemeralPassword) != 0 ||
		live == nil && approval.SessionID != "" || live != nil && (approval.SessionID == "" || live.SessionID() != approval.SessionID) {
		return observationFailure(diagnosticFailure("invalid", ErrDiagnosticInvalid))
	}
	if approval.MaxOutputBytes < MaxDiagnosticOutputBytes {
		return observationFailure(diagnosticFailure("budget", ErrDiagnosticUnavailable))
	}
	if b.check == "http" && (approval.From.IsZero() || !approval.From.Before(approval.Until) || approval.Until.Sub(approval.From) > 30*time.Minute || approval.Until.After(time.Now())) {
		return observationFailure(diagnosticFailure("invalid", ErrDiagnosticInvalid))
	}
	deadline := approval.Expires
	if p.expires.Before(deadline) {
		deadline = p.expires
	}
	if !time.Now().Before(deadline) {
		return observationFailure(diagnosticFailure("expired", ErrDiagnosticInvalid))
	}
	timed, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	pre, cancel := context.WithDeadline(timed, deadline)
	defer cancel()
	permission := DiagnosticApproval{Expires: deadline, Validate: approval.Validate}
	validate := func() error { return p.validateDiagnostic(pre, permission, live) }
	before := func(err error) ObservationSample {
		return observationFailure(diagnosticBeforeExec(timed, deadline, err))
	}
	if err := validate(); err != nil {
		return before(err)
	}
	if len(p.rules) > 0 && !approval.Confirmed {
		return before(ErrSnippetBlocked)
	}
	if err := b.store.BeginObservation(pre, p.host, audit, approval.SessionID, len(p.rules) > 0); err != nil {
		failure := before(err)
		failure.AuditError = pre.Err() == nil
		return failure
	}
	started = true
	if live == nil {
		if err := validate(); err != nil {
			return before(err)
		}
		cfg.Host, cfg.diagnosticRoute = &p.host, b.route
		var err error
		owned, err = DialTransport(pre, cfg)
		if err != nil {
			failure := before(err)
			failure.AuditError = errors.Is(err, errDiagnosticAudit)
			return failure
		}
		defer owned.Close()
		live = owned
		if err := b.store.BindObservationSession(pre, audit, live.SessionID()); err != nil {
			failure := before(err)
			failure.AuditError = pre.Err() == nil
			return failure
		}
	}
	if err := validate(); err != nil {
		return before(err)
	}
	if len(p.rules) > 0 {
		if err := b.store.RecordObservationOverride(pre, p.host, audit, live.SessionID(), p.rules); err != nil {
			failure := before(err)
			failure.AuditError = pre.Err() == nil
			return failure
		}
		override = true
	}
	result, submitted = live.observe(pre, b.check, p.command, *b.observation, approval, validate)
	if err := validate(); err != nil {
		failure := before(err)
		failure.Bytes, failure.AuditError = result.Bytes, result.AuditError
		return failure
	}
	return result
}

func (s *LiveSession) observe(ctx context.Context, check, command string, scope ObservationScope, a ObservationApproval, validate func() error) (ObservationSample, bool) {
	// Duplicate inventory entries for one verified server and log represent
	// the same traffic stream. Do not expose names, addresses or file paths.
	identity := fmt.Appendf(nil, "%s/%s", s.serverFingerprint, check)
	switch check {
	case "http":
		identity = fmt.Appendf(identity, "/%q/%q/%q/%d", agentUnit(scope.Service), scope.LogPath, scope.Route, scope.Port)
	case "config":
		identity = fmt.Appendf(identity, "/%q/%q", agentUnit(scope.Service), scope.ConfigPath)
	case "service":
		identity = fmt.Appendf(identity, "/%q", agentUnit(scope.Service))
	}
	source := fmt.Sprintf("%x", sha256.Sum256(identity))
	cursor := &ObservationCursor{task: a.TaskID, source: source, version: a.Version, hostID: s.host.ID, sample: a.Sample, session: a.SessionID, until: a.Until}
	prior := a.Previous
	if prior != nil && (prior.task != cursor.task || prior.source != source || prior.hostID != cursor.hostID || prior.version != a.Version ||
		prior.sample >= a.Sample || prior.session != a.SessionID) {
		return observationFailure(diagnosticFailure("invalid", ErrDiagnosticInvalid)), false
	}
	var sample ObservationSample
	var submitted bool
	switch check {
	case "resources":
		sample, submitted = s.observeResources(ctx, prior, cursor, validate)
	case "service":
		cmd, sent := s.runCheckedCommand(ctx, command, ctx, validate)
		sample = observedService(ctx, scope.Service, cmd, sent)
		submitted = sent
	case "config", "http":
		sample, submitted = s.observeFile(ctx, scope, check, a, prior, cursor, validate)
	}
	sample.SourceID = source
	return sample, submitted
}

func (s *LiveSession) observeResources(ctx context.Context, prior, next *ObservationCursor, validate func() error) (ObservationSample, bool) {
	deadline, _ := ctx.Deadline()
	read, err := s.collectServerStats(ctx, validate)
	if err != nil {
		return observationFailure(diagnosticBeforeExec(ctx, deadline, err)), false
	}
	if read.command.Err != nil || read.command.Truncated || len(read.command.Output) > MaxDiagnosticOutputBytes {
		return observedCommandFailure(ctx, read.command, read.submitted), read.submitted
	}
	var previous ServerStats
	if prior != nil && next.sample == prior.sample+1 {
		previous = prior.stats
	}
	stats, err := parseServerStats(read.command.Output, previous, read.at)
	if err != nil {
		return ObservationSample{Status: "unavailable", Reason: "unavailable", Bytes: len(read.command.Output), Err: ErrDiagnosticUnavailable}, read.submitted
	}
	next.stats = ServerStats{Time: stats.Time, Uptime: stats.Uptime, cpuTotal: stats.cpuTotal, cpuIdle: stats.cpuIdle}
	out := ObservationSample{Status: "success", Next: next, At: read.at, Bytes: len(read.command.Output), Facts: map[string]int64{"memory_percent": int64(100 * float64(stats.MemoryUsed) / float64(stats.MemoryTotal))}}
	switch {
	case previous.Time.IsZero():
		out.Reason = "no_baseline"
	case stats.CPU < 0:
		out.Reason = "reset"
	default:
		out.Facts["cpu_percent"] = int64(math.Round(stats.CPU))
	}
	return out, read.submitted
}

func observedCommandFailure(ctx context.Context, cmd CommandResult, sent bool) ObservationSample {
	if cmd.Truncated || len(cmd.Output) > MaxDiagnosticOutputBytes {
		return ObservationSample{Status: "unavailable", Reason: "truncated", Bytes: MaxDiagnosticOutputBytes, Truncated: true, Err: ErrDiagnosticUnavailable}
	}
	deadline, _ := ctx.Deadline()
	sample := observationFailure(diagnosticOutcome(ctx, deadline, cmd, sent))
	sample.Bytes = len(cmd.Output)
	return sample
}

func observedService(ctx context.Context, service string, cmd CommandResult, sent bool) ObservationSample {
	if cmd.Err != nil || cmd.Truncated || len(cmd.Output) > MaxDiagnosticOutputBytes {
		return observedCommandFailure(ctx, cmd, sent)
	}
	result := agentInstanceResult(AgentScope{Service: service}, "service", cmd.Output)
	active, valid := result.Facts["service_active"]
	if !valid {
		return ObservationSample{Status: "unavailable", Reason: "unavailable", Bytes: len(cmd.Output), Err: ErrDiagnosticUnavailable}
	}
	sample := ObservationSample{Status: "success", Bytes: len(cmd.Output), Facts: map[string]int64{"service_active": active}}
	if port := result.Facts["listen_port"]; port > 0 {
		sample.Facts["listen_port"] = port
	}
	for line := range strings.SplitSeq(cmd.Output, "\n") {
		if v, ok := strings.CutPrefix(line, "Version="); ok && ValidObservationVersion(v) {
			sample.ServiceVersion = v
		}
	}
	return sample
}
