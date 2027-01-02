package sshproxy

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/store"
)

// ScriptPlan binds an explicit preview to one host, one command and one use.
// No raw script, input values or result text are written to the audit log.
type ScriptPlan struct {
	host       store.Host
	command    string
	rules      []string
	confirm    string
	expires    time.Time
	used       atomic.Bool
	diagnostic *diagnosticBinding
}

func (p *ScriptPlan) Confirmation() string { return p.confirm }

func scriptRules(policy *guardPolicy, command string) ([]guardRule, error) {
	matches, incomplete := policy.match(command, false)
	if incomplete {
		return nil, errors.New("脚本不完整，请检查引号和续行")
	}
	// Custom rules may be anchored to a single line. Check each line in
	// addition to parsing the entire script (including heredocs and cd).
	if strings.Contains(command, "\n") {
		for _, rule := range policy.custom {
			if policy.exempt[rule.id] || slices.ContainsFunc(matches, func(m guardRule) bool { return m.id == rule.id }) {
				continue
			}
			for line := range strings.SplitSeq(command, "\n") {
				if rule.pattern.MatchString(strings.TrimSpace(line)) {
					matches = append(matches, rule)
					break
				}
			}
		}
	}
	return matches, nil
}

func PrepareScript(ctx context.Context, st *store.Store, vault *crypto.Vault, host store.Host, command string) (*ScriptPlan, error) {
	return prepareScript(ctx, st, vault, host, command, nil)
}

func prepareScript(ctx context.Context, st *store.Store, vault *crypto.Vault, host store.Host, command string, diagnostic *diagnosticBinding) (*ScriptPlan, error) {
	if err := store.ValidateScript([]byte(command)); err != nil {
		return nil, err
	}
	if host.ID <= 0 || host.RouteMode == store.RoutePTYJump || host.IsJumpServer || host.RoutePending {
		return nil, errors.New("此主机不支持独立执行脚本")
	}
	policy, err := loadGuardPolicy(ctx, st, vault, host.ID)
	if err != nil {
		return nil, err
	}
	rules, err := scriptRules(policy, command)
	if err != nil {
		return nil, err
	}
	p := &ScriptPlan{host: host, command: command, expires: time.Now().Add(time.Minute), diagnostic: diagnostic}
	var names []string
	for _, rule := range rules {
		if rule.action != "confirm" {
			if diagnostic != nil {
				// The scheduler records this decision with the task and attempt.
				return nil, ErrSnippetBlocked
			}
			st.AddAuditLog(host.ID, host.Name, "BLOCKED_CMD", "WARN", "desktop-local", "批量执行 · "+rule.name)
			return nil, fmt.Errorf("%w：%s", ErrSnippetBlocked, rule.name)
		}
		p.rules = append(p.rules, rule.id)
		if diagnostic != nil && rule.pattern != nil {
			diagnostic.patterns = append(diagnostic.patterns, rule.pattern.String())
		}
		names = append(names, rule.name)
	}
	p.confirm = strings.Join(names, "、")
	return p, nil
}

func (p *ScriptPlan) matches(h *store.Host) bool {
	return h != nil && p.host.SameSSHRoute(*h)
}

// Run reuses a selected connection, or dials a dedicated transport for a
// saved host. An expired or changed target never silently falls back to another.
func (p *ScriptPlan) Run(ctx context.Context, cfg BridgeConfig, live *LiveSession, confirmed bool) CommandResult {
	invalid := CommandResult{Err: errors.New("主机、规则或确认状态已变更，请重新预览")}
	if p.diagnostic != nil || !p.used.CompareAndSwap(false, true) || !p.matches(cfg.Host) || (len(p.rules) > 0 && !confirmed) {
		return invalid
	}
	current, err := cfg.Store.GetHost(p.host.ID)
	if err != nil {
		return CommandResult{Err: err}
	}
	if !p.matches(current) || current.GroupID != p.host.GroupID || current.RoutePending || current.IsJumpServer || current.AuthType == store.AuthPending {
		return invalid
	}
	if live == nil {
		cfg.Host = current
		live, err = DialTransport(ctx, cfg)
		if err != nil {
			return CommandResult{Err: err}
		}
		defer live.Close()
	} else if !p.matches(live.host) || live.ptyJumpMode {
		return invalid
	}
	fresh, err := PrepareScript(ctx, cfg.Store, cfg.Vault, *current, p.command)
	if err != nil {
		return CommandResult{Err: err}
	}
	if !slices.Equal(fresh.rules, p.rules) || fresh.confirm != p.confirm {
		return invalid
	}
	id := randomSessionID()
	if len(p.rules) > 0 {
		if time.Now().After(p.expires) {
			return invalid
		}
		if err := cfg.Store.RecordGuardOverride(ctx, current.ID, current.Name, live.SessionID(), id, cfg.ClientIP, "批量脚本", p.rules); err != nil {
			return CommandResult{Err: err}
		}
	}
	if ctx.Err() != nil {
		return CommandResult{Err: ctx.Err()}
	}
	if !cfg.Vault.IsUnlocked() {
		return CommandResult{Err: crypto.ErrVaultLocked}
	}
	detail := "operation=" + id + " session=" + live.SessionID()
	cfg.Store.AddAuditLog(current.ID, current.Name, "SCRIPT_START", "INFO", cfg.ClientIP, detail)
	result := live.runCommand(ctx, p.command)
	state := "INFO"
	if result.Err != nil {
		state = "WARN"
	}
	cfg.Store.AddAuditLog(current.ID, current.Name, "SCRIPT_END", state, cfg.ClientIP, detail)
	return result
}
