package sshproxy

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/store"
)

type BuiltinGuardRule struct{ ID, Name string }

var BuiltinGuardRules = []BuiltinGuardRule{
	{"rm-critical", ruleRmCritical}, {"find-delete", ruleFindDelete}, {"mv-critical", ruleMvCritical},
	{"disk-wipe", ruleDiskWipe}, {"dd-device", ruleDDDevice}, {"device-write", ruleDevWrite},
	{"fork-bomb", ruleForkBomb}, {"permissions", rulePermissions}, {"power", rulePower}, {"firewall", ruleFirewall},
}

type guardRule struct {
	id, name, action string
	pattern          *regexp.Regexp
}
type guardPolicy struct {
	builtin map[string]guardRule
	custom  []guardRule
	exempt  map[string]bool
}

func loadGuardPolicy(ctx context.Context, st *store.Store, vault *crypto.Vault, hostID int64) (*guardPolicy, error) {
	actions, err := st.GuardBuiltinActions(ctx)
	if err != nil {
		return nil, err
	}
	exceptions, err := st.GuardExceptions(ctx, hostID)
	if err != nil {
		return nil, err
	}
	custom, err := st.ListGuardRules(ctx, vault)
	if err != nil {
		return nil, err
	}
	policy := &guardPolicy{builtin: make(map[string]guardRule), exempt: exceptions}
	for _, rule := range BuiltinGuardRules {
		action := actions[rule.ID]
		if action == "" {
			action = "block"
		}
		if action != "block" && action != "confirm" {
			return nil, fmt.Errorf("内置守卫规则动作无效: %s", rule.ID)
		}
		policy.builtin[rule.Name] = guardRule{id: rule.ID, name: rule.Name, action: action}
	}
	for _, rule := range custom {
		pattern, err := regexp.Compile(rule.Pattern)
		if err != nil {
			return nil, err
		}
		policy.custom = append(policy.custom, guardRule{id: fmt.Sprintf("custom:%d", rule.ID), name: rule.Name, action: rule.Action, pattern: pattern})
	}
	return policy, nil
}

func (p *guardPolicy) match(line string, partial bool) ([]guardRule, bool) {
	ignored := make(map[string]bool)
	var matches []guardRule
	incomplete := false
	for {
		verdict := analyzeDepthIgnoring(line, partial, "", 0, ignored)
		incomplete = verdict.Incomplete
		if !verdict.Hit {
			break
		}
		name := strings.TrimSuffix(verdict.Rule, partialRuleSuffix)
		ignored[name] = true
		rule, ok := p.builtin[name]
		if !ok {
			rule = guardRule{id: name, name: name, action: "block"}
		}
		if p.exempt[rule.id] {
			continue
		}
		matches = append(matches, rule)
	}
	for _, rule := range p.custom {
		if p.exempt[rule.id] || !rule.pattern.MatchString(line) {
			continue
		}
		matches = append(matches, rule)
	}
	return matches, incomplete
}
