package sshproxy

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
)

var (
	ErrDiagnosticUnavailable = errors.New("诊断检查不可用")
	ErrDiagnosticInvalid     = errors.New("诊断授权或目标已变更，请重新预览")
	errDiagnosticAudit       = errors.New("诊断连接审计未完成")
)

// DiagnosticCommand is the entire static fleet catalog. Agent checks have
// their own scope and must never become valid batch plan steps.
func DiagnosticCommand(check string) string {
	switch check {
	case "disk":
		return "LC_ALL=C /bin/df -Pk"
	case "inode":
		return "LC_ALL=C /bin/df -Pi"
	case "kernel":
		return "LC_ALL=C /bin/uname -r"
	default:
		return ""
	}
}

const MaxDiagnosticOutputBytes = 64 << 10

type DiagnosticApproval struct {
	TaskID, OperationID    string
	SessionID              string // Required for a check bound to an interactive agent task.
	Step, Attempt, Version int
	MaxOutputBytes         int // A positive task allowance can lower the per-check limit.
	Expires                time.Time
	Confirmed              bool
	Validate               func(context.Context) error
}

type DiagnosticResult struct {
	CommandResult
	Status     string
	AuditError bool
	Facts      map[string]int64 // Validated fields eligible for separate sharing approval.
}

type diagnosticBinding struct {
	check       string
	agent       *AgentScope
	remediation *remediationCommand
	observation *ObservationScope
	store       *store.Store
	vault       *crypto.Vault
	revision    uint64
	route       []store.Host
	identities  [][32]byte
	patterns    []string
}

// The digest stays in memory. It also covers a shared credential replaced
// in-place under the same SSH key ID.
func diagnosticIdentity(ctx context.Context, st *store.Store, h store.Host, inv *store.RouteInventory) ([32]byte, error) {
	var key store.SSHKey
	if h.AuthType == store.AuthPrivateKey && h.SSHKeyID != 0 {
		if inv != nil {
			var found bool
			key, found = inv.Keys[h.SSHKeyID]
			if !found {
				return [32]byte{}, store.ErrNotFound
			}
		} else {
			current, err := st.GetSSHKeyContext(ctx, h.SSHKeyID)
			if err != nil {
				return [32]byte{}, err
			}
			key = *current
		}
	}
	if h.RouteMode == "" {
		h.RouteMode = store.RouteTCPJump
	}
	return sha256.Sum256(fmt.Appendf(nil, "%s|%d|%v|%t|%t|%q|%q|%q|%q|%q",
		BuildJumpRouteHash([]store.Host{h}), h.GroupID, h.JumpIDs, h.KeyboardInteractive, h.ForwardAgent,
		h.EncSecretDEK, h.EncPassDEK, key.Secret, key.Pass, key.Certificate)), nil
}

func diagnosticHost(h store.Host) bool {
	return h.ID > 0 && !h.RoutePending && h.RouteMode != store.RoutePTYJump && !h.IsJumpServer && h.AuthType != store.AuthPending
}

// MatchesDiagnosticRoute checks the original transport, including every
// authenticated jump. It never opens a channel or falls back to another tab.
func (s *LiveSession) MatchesDiagnosticRoute(route []store.Host) bool {
	return s.MatchesDiagnosticRouteContext(context.Background(), route)
}

func (s *LiveSession) MatchesDiagnosticRouteContext(ctx context.Context, route []store.Host) bool {
	return s.matchesDiagnosticRoute(ctx, route, nil)
}

// MatchesDiagnosticInventory uses the same snapshot for the route and its
// shared credentials, even when a task references the same jump many times.
func (s *LiveSession) MatchesDiagnosticInventory(route []store.Host, inv *store.RouteInventory) bool {
	return inv != nil && s.matchesDiagnosticRoute(context.Background(), route, inv)
}

func (s *LiveSession) TransportOpen() bool {
	select {
	case <-s.done:
		return false
	case <-s.transportDone:
		return false
	default:
		return true
	}
}

func (s *LiveSession) matchesDiagnosticRoute(ctx context.Context, route []store.Host, inv *store.RouteInventory) bool {
	if ctx.Err() != nil || s == nil || s.ptyJumpMode || s.client == nil || len(route) == 0 || len(route) != len(s.routeHosts) ||
		s.serverFingerprint != route[len(route)-1].KnownHostFP || !s.TransportOpen() {
		return false
	}
	for i, h := range route {
		ep := s.routeHosts[i]
		if !diagnosticHost(h) || ep.ID != h.ID || ep.Address != h.Address || ep.Port != h.Port || h.KnownHostFP == "" || h.KnownHostFP != ep.fingerprint {
			return false
		}
		identity, err := diagnosticIdentity(ctx, s.store, h, inv)
		if err != nil || identity != ep.identity {
			return false
		}
	}
	return ctx.Err() == nil
}

// ListHosts intentionally omits encrypted credentials. The caller's snapshot
// can be either an inventory entry or a full host returned by GetHost.
func matchesDiagnosticSource(host, current store.Host) bool {
	return diagnosticHost(host) && host.SameSSHRoute(current) && host.GroupID == current.GroupID &&
		host.AuthType == current.AuthType && host.AgentProvider == current.AgentProvider && host.AgentPipe == current.AgentPipe &&
		host.SSHKeyID == current.SSHKeyID && host.KeyboardInteractive == current.KeyboardInteractive &&
		(host.KnownHostFP == "" || host.KnownHostFP == current.KnownHostFP) &&
		(host.EncSecretDEK == "" || host.EncSecretDEK == current.EncSecretDEK && host.EncSecretData == current.EncSecretData) &&
		(host.EncPassDEK == "" || host.EncPassDEK == current.EncPassDEK && host.EncPassData == current.EncPassData)
}

func PrepareDiagnostic(ctx context.Context, st *store.Store, vault *crypto.Vault, host store.Host, check string) (*ScriptPlan, error) {
	command := DiagnosticCommand(check)
	if command == "" {
		return nil, ErrDiagnosticUnavailable
	}
	return prepareDiagnostic(ctx, st, vault, host, check, command, nil)
}

func prepareDiagnostic(ctx context.Context, st *store.Store, vault *crypto.Vault, host store.Host, check, command string, agent *AgentScope) (*ScriptPlan, error) {
	if !diagnosticHost(host) || st == nil || vault == nil {
		return nil, ErrDiagnosticUnavailable
	}
	revision, err := vault.Revision()
	if err != nil {
		return nil, err
	}
	current, err := st.GetHostContext(ctx, host.ID)
	if err != nil || !matchesDiagnosticSource(host, *current) {
		return nil, ErrDiagnosticInvalid
	}
	route, err := st.ResolveRoute(ctx, *current)
	if err != nil {
		return nil, ErrDiagnosticInvalid
	}
	binding := &diagnosticBinding{check: check, agent: agent, store: st, vault: vault, revision: revision, route: route}
	for _, h := range route {
		if !diagnosticHost(h) || h.KnownHostFP == "" {
			return nil, ErrDiagnosticUnavailable
		}
		identity, err := diagnosticIdentity(ctx, st, h, nil)
		if err != nil {
			return nil, ErrDiagnosticInvalid
		}
		binding.identities = append(binding.identities, identity)
	}
	if command == "" {
		// Pure SFTP operations have no shell command to match against a guard.
		return &ScriptPlan{host: *current, expires: time.Now().Add(time.Minute), diagnostic: binding}, nil
	}
	return prepareScript(ctx, st, vault, *current, command, binding)
}

func (p *ScriptPlan) validateDiagnostic(ctx context.Context, approval DiagnosticApproval, live *LiveSession) error {
	b := p.diagnostic
	if err := ctx.Err(); err != nil {
		return err
	}
	if approval.Validate == nil || approval.Validate(ctx) != nil {
		return ErrDiagnosticInvalid
	}
	var fresh *ScriptPlan
	var err error
	if b.agent != nil || b.remediation != nil {
		if live == nil || live.session == nil || approval.SessionID == "" || live.SessionID() != approval.SessionID {
			return ErrDiagnosticInvalid
		}
	}
	switch {
	case b.observation != nil:
		fresh, err = PrepareObservation(ctx, b.store, b.vault, p.host, *b.observation, b.check)
	case b.remediation != nil:
		fresh, err = PrepareRemediationCommand(ctx, b.store, b.vault, p.host, b.check, b.remediation.service, b.remediation.config)
	case b.agent != nil:
		fresh, err = PrepareAgentCheck(ctx, b.store, b.vault, p.host, *b.agent, b.check)
	default:
		fresh, err = PrepareDiagnostic(ctx, b.store, b.vault, p.host, b.check)
	}
	if err != nil {
		return err
	}
	if fresh.command != p.command || fresh.diagnostic.revision != b.revision || !slices.Equal(fresh.diagnostic.identities, b.identities) ||
		!slices.Equal(fresh.diagnostic.patterns, b.patterns) ||
		!slices.Equal(fresh.rules, p.rules) || fresh.confirm != p.confirm {
		return ErrDiagnosticInvalid
	}
	for i, h := range fresh.diagnostic.route {
		if h.KnownHostFP != b.route[i].KnownHostFP {
			return ErrDiagnosticInvalid
		}
	}
	if live != nil && (live.store != b.store || !live.MatchesDiagnosticRouteContext(ctx, b.route)) {
		return ErrDiagnosticInvalid
	}
	if _, err := b.vault.MetadataAt(b.revision); err != nil {
		return ErrDiagnosticInvalid
	}
	if !time.Now().Before(approval.Expires) || !time.Now().Before(p.expires) {
		return ErrDiagnosticInvalid
	}
	return ctx.Err()
}

func diagnosticFailure(status string, err error) DiagnosticResult {
	return DiagnosticResult{CommandResult: CommandResult{Err: err}, Status: status}
}

func diagnosticBeforeExec(ctx context.Context, deadline time.Time, err error) DiagnosticResult {
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return diagnosticFailure("cancelled", ctx.Err())
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return diagnosticFailure("timeout", ctx.Err())
	case !time.Now().Before(deadline):
		return diagnosticFailure("expired", ErrDiagnosticInvalid)
	case errors.Is(err, ErrSnippetBlocked):
		return diagnosticFailure("blocked", ErrSnippetBlocked)
	case errors.Is(err, ErrDiagnosticUnavailable):
		return diagnosticFailure("unavailable", ErrDiagnosticUnavailable)
	case errors.Is(err, ErrDiagnosticInvalid), errors.Is(err, crypto.ErrVaultLocked):
		return diagnosticFailure("invalid", ErrDiagnosticInvalid)
	default:
		return diagnosticFailure("failed", ErrDiagnosticUnavailable)
	}
}

func (p *ScriptPlan) RunDiagnostic(ctx context.Context, cfg BridgeConfig, live *LiveSession, approval DiagnosticApproval) (result DiagnosticResult) {
	if p == nil || p.diagnostic == nil || p.diagnostic.remediation != nil || p.diagnostic.observation != nil || !p.used.CompareAndSwap(false, true) {
		return diagnosticFailure("invalid", ErrDiagnosticInvalid)
	}
	b := p.diagnostic
	audit := store.DiagnosticAudit{TaskID: approval.TaskID, OperationID: approval.OperationID,
		Check: b.check, Step: approval.Step, Attempt: approval.Attempt, Version: approval.Version}
	if !audit.Valid() {
		return diagnosticFailure("invalid", ErrDiagnosticInvalid)
	}
	var started, override, submitted, transportAuditError bool
	var owned *LiveSession
	defer func() {
		// Cancellation revokes execution, not the obligation to record its outcome.
		finish, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		var err error
		if started {
			err = b.store.FinishDiagnostic(finish, audit.OperationID, result.Status, result.Truncated)
		} else if !result.AuditError {
			err = b.store.RecordDiagnosticSkip(finish, p.host, audit.TaskID, audit.OperationID, audit.Check,
				audit.Step, audit.Attempt, audit.Version, result.Status)
		}
		if override && !submitted {
			err = errors.Join(err, b.store.RecordGuardOverrideSendFailure(finish, audit.OperationID+":guard"))
		}
		if owned != nil {
			err = errors.Join(err, owned.auditDisconnect(finish))
		}
		result.AuditError = result.AuditError || transportAuditError || err != nil
	}()
	if cfg.Store != b.store || cfg.Vault != b.vault || cfg.Host == nil || !matchesDiagnosticSource(*cfg.Host, p.host) ||
		cfg.EphemeralTrust != nil || len(cfg.EphemeralPassword) != 0 {
		return diagnosticFailure("invalid", ErrDiagnosticInvalid)
	}
	deadline := approval.Expires
	if p.expires.Before(deadline) {
		deadline = p.expires
	}
	if b.agent != nil {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, 30*time.Second)
		defer stop()
	}
	pre, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	if err := p.validateDiagnostic(pre, approval, live); err != nil {
		return diagnosticBeforeExec(ctx, deadline, err)
	}
	if len(p.rules) != 0 && !approval.Confirmed {
		return diagnosticFailure("blocked", ErrSnippetBlocked)
	}
	if live == nil {
		cfg.Host, cfg.diagnosticRoute = &p.host, b.route
		var err error
		live, err = DialTransport(pre, cfg)
		if err != nil {
			transportAuditError = errors.Is(err, errDiagnosticAudit)
			return diagnosticBeforeExec(ctx, deadline, err)
		}
		owned = live
		defer live.Close()
		if err := p.validateDiagnostic(pre, approval, live); err != nil {
			return diagnosticBeforeExec(ctx, deadline, err)
		}
	}
	if err := b.store.BeginDiagnostic(pre, p.host, audit, live.SessionID(), len(p.rules) != 0); err != nil {
		result = diagnosticBeforeExec(ctx, deadline, err)
		result.AuditError = pre.Err() == nil
		return result
	}
	started = true
	if len(p.rules) > 0 {
		if err := b.store.RecordDiagnosticOverride(pre, p.host, audit, live.SessionID(), p.rules); err != nil {
			result = diagnosticBeforeExec(ctx, deadline, err)
			result.AuditError = pre.Err() == nil
			return result
		}
		override = true
	}
	validate := func() error {
		return p.validateDiagnostic(pre, approval, live)
	}
	if b.agent != nil {
		result, submitted = live.runAgentCheck(pre, *b.agent, b.check, p.command, validate)
		for key, value := range result.Facts {
			if !AgentFactAllowed(b.check, key, value) {
				result.Status, result.Err = "unavailable", ErrDiagnosticUnavailable
				break
			}
		}
	} else {
		var command CommandResult
		command, submitted = live.runCheckedCommand(ctx, p.command, pre, validate)
		result = diagnosticOutcome(ctx, deadline, command, submitted)
	}
	limit := MaxDiagnosticOutputBytes
	if approval.MaxOutputBytes > 0 {
		limit = min(limit, approval.MaxOutputBytes)
	}
	if len(result.Output) > limit {
		for limit > 0 && !utf8.RuneStart(result.Output[limit]) {
			limit--
		}
		result.Output = strings.Clone(result.Output[:limit])
		result.Truncated = true
	}
	if result.Truncated || result.Status != "success" {
		result.Facts = nil
	}
	return result
}

func diagnosticOutcome(ctx context.Context, deadline time.Time, command CommandResult, submitted bool) DiagnosticResult {
	if !submitted {
		return diagnosticBeforeExec(ctx, deadline, command.Err)
	}
	result := DiagnosticResult{CommandResult: command}
	var exit *ssh.ExitError
	switch {
	case result.Err == nil:
		result.Status = "success"
	case errors.As(result.Err, &exit):
		result.Status, result.Err = "failed", errors.New("诊断检查失败")
		if exit.ExitStatus() == 126 || exit.ExitStatus() == 127 || strings.Contains(result.Output, "illegal option") ||
			strings.Contains(result.Output, "invalid option") || strings.Contains(result.Output, "unrecognized option") {
			result.Status, result.Err = "unavailable", ErrDiagnosticUnavailable
		}
	case strings.HasPrefix(result.Err.Error(), "ssh: command "):
		result.Status, result.Err = "unavailable", ErrDiagnosticUnavailable
	default:
		result.Status, result.Err = "unknown", io.ErrUnexpectedEOF
	}
	return result
}
