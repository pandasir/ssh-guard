package sshproxy

import (
	"context"
	"regexp"
	"strings"
	"time"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/store"
)

type remediationCommand struct {
	service, config string
}

var nginxConfigPath = regexp.MustCompile("^/[A-Za-z0-9_@+./-]+$")

// Nginx rewrites argv into a single master-process title. Accept only a
// literal absolute -c or the same executable's explicit build-time default.
// Keep process arguments local to the host. Ambiguous options fail closed.
const nginxBinding = `show_unit() {
    systemctl show --no-pager -p Id -p LoadState -p ActiveState -p MainPID -- "$unit"
}
state=$(show_unit) || exit 126
printf '%s\n' "$state" | grep -Fxq "Id=$unit" || exit 126
printf '%s\n' "$state" | grep -Fxq 'LoadState=loaded' || exit 126
printf '%s\n' "$state" | grep -Fxq 'ActiveState=active' || exit 126
pid=$(printf '%s\n' "$state" | sed -n 's/^MainPID=\([1-9][0-9]*\)$/\1/p')
[ -n "$pid" ] || exit 126
exe=$(command -v nginx) || exit 127
[ "$exe" -ef "/proc/$pid/exe" ] || exit 126
args=$(tr '\000' '\n' < "/proc/$pid/cmdline") || exit 126
loaded=$(printf '%s\n' "$args" | awk '
    NR != 1 || !/^nginx: master process / { exit 1 }
    {
        sub(/^nginx: master process /, "")
        sub(/ -g (daemon (on|off); ?)?(master_process on; ?)?$/, "")
        if ($1 !~ /(^|\/)nginx$/) exit 1
        if (NF == 1) print "default"
        else if (NF == 3 && $2 == "-c" && $3 ~ /^\//) print $3
        else if (NF == 2 && $2 ~ /^-c\//) print substr($2, 3)
        else exit 1
    }') || exit 126
if [ "$loaded" = default ]; then
    loaded=$(nginx -V 2>&1 | awk '{for (i=1;i<=NF;i++) if ($i ~ /^--conf-path=\//) print substr($i,13)}') || exit 126
fi
[ "$loaded" = "$config" ] || exit 126
current=$(show_unit) || exit 126
[ "$state" = "$current" ] && [ "$exe" -ef "/proc/$pid/exe" ] || exit 126
`

// RemediationCommand builds the exact reviewed operation, never a model
// supplied shell fragment. No service manager interaction may request a TTY.
func RemediationCommand(kind, service, config string) (string, error) {
	if !agentServiceName.MatchString(service) || config != "" && (!validAgentPath(config) || !nginxConfigPath.MatchString(config)) {
		return "", ErrDiagnosticInvalid
	}
	unit := "'" + agentUnit(service) + "'"
	const systemctl = "LC_ALL=C systemctl --no-ask-password "
	if kind == "status" {
		return systemctl + "is-active -- " + unit, nil
	}
	if config == "" {
		return "", ErrDiagnosticInvalid
	}
	preflight := "export LC_ALL=C\nunit=" + unit + "\nconfig='" + config + "'\n" + nginxBinding
	switch kind {
	case "validate":
		return preflight + "LC_ALL=C nginx -t -c '" + config + "'", nil
	case "reload", "restart":
		return preflight + systemctl + kind + " -- " + unit, nil
	default:
		return "", ErrDiagnosticUnavailable
	}
}

func PrepareRemediationCommand(ctx context.Context, st *store.Store, vault *crypto.Vault, host store.Host, kind, service, config string) (*ScriptPlan, error) {
	command, err := RemediationCommand(kind, service, config)
	if err != nil {
		return nil, err
	}
	p, err := prepareDiagnostic(ctx, st, vault, host, kind, command, nil)
	if err != nil {
		return nil, err
	}
	p.diagnostic.remediation = &remediationCommand{service: service, config: config}
	p.expires = time.Now().Add(5 * time.Minute)
	return p, nil
}

// RunRemediation requires an existing operation intent and the original
// terminal. The coordinator finishes the audit after receiving the outcome.
func (p *ScriptPlan) RunRemediation(ctx context.Context, cfg BridgeConfig, live *LiveSession, approval DiagnosticApproval) (result DiagnosticResult) {
	if p == nil || p.diagnostic == nil || p.diagnostic.remediation == nil || !p.used.CompareAndSwap(false, true) {
		return diagnosticFailure("invalid", ErrDiagnosticInvalid)
	}
	b := p.diagnostic
	if cfg.Store != b.store || cfg.Vault != b.vault || cfg.Host == nil || !matchesDiagnosticSource(*cfg.Host, p.host) || cfg.EphemeralTrust != nil || len(cfg.EphemeralPassword) != 0 {
		return diagnosticFailure("invalid", ErrDiagnosticInvalid)
	}
	record := store.RemediationAudit{TaskID: approval.TaskID, OperationID: approval.OperationID, SessionID: approval.SessionID,
		Step: approval.Step, Version: approval.Version, Kind: b.check, Service: b.remediation.service, ConfigPath: b.remediation.config}
	deadline := approval.Expires
	if p.expires.Before(deadline) {
		deadline = p.expires
	}
	ctx, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	pre, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	if err := p.validateDiagnostic(pre, approval, live); err != nil {
		return diagnosticBeforeExec(ctx, deadline, err)
	}
	if len(p.rules) > 0 && !approval.Confirmed {
		return diagnosticFailure("blocked", ErrSnippetBlocked)
	}
	if err := b.store.ClaimRemediationCommand(pre, p.host, record); err != nil {
		result = diagnosticBeforeExec(ctx, deadline, err)
		result.AuditError = pre.Err() == nil
		return result
	}
	if len(p.rules) > 0 {
		if err := b.store.RecordRemediationOverride(pre, p.host, record, p.rules); err != nil {
			result = diagnosticBeforeExec(ctx, deadline, err)
			result.AuditError = pre.Err() == nil
			return result
		}
	}
	cmd, submitted := live.runCheckedCommand(ctx, p.command, pre, func() error {
		return p.validateDiagnostic(pre, approval, live)
	})
	result = diagnosticOutcome(ctx, deadline, cmd, submitted)
	if !submitted && len(p.rules) > 0 {
		writeCtx, done := context.WithTimeout(context.Background(), time.Second)
		defer done()
		result.AuditError = b.store.RecordGuardOverrideSendFailure(writeCtx, approval.OperationID+":guard") != nil
	}
	// Diagnostics can contain secret file paths and inline configuration. Only
	// return known status text that the coordinator can safely present.
	result.Output = ""
	if result.Status != "success" {
		return result
	}
	if cmd.Truncated || (approval.MaxOutputBytes > 0 && len(cmd.Output) > approval.MaxOutputBytes) {
		result.Truncated = true
		result.Status, result.Err = "failed", ErrDiagnosticUnavailable
		if b.check == "reload" || b.check == "restart" {
			result.Status = "unknown"
		}
		return result
	}
	switch b.check {
	case "validate":
		want := "nginx: configuration file " + record.ConfigPath + " test is successful"
		if !strings.Contains("\n"+strings.ReplaceAll(cmd.Output, "\r\n", "\n")+"\n", "\n"+want+"\n") {
			return diagnosticFailure("failed", ErrDiagnosticUnavailable)
		}
		result.Output = want
	case "status":
		if strings.TrimSpace(cmd.Output) != "active" {
			return diagnosticFailure("failed", ErrDiagnosticUnavailable)
		}
		result.Output = "active"
	}
	return result
}
