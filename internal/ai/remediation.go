package ai

import (
	"errors"
	"path"
	"strings"
	"unicode/utf8"

	"ssh-guard/internal/sshproxy"
)

// A plan contains only local action IDs. The model can suggest a replacement
// for a selected fragment, but never supplies an executable plan or command.
type RemediationStep struct {
	Kind     string
	Requires int // one-based previous step, zero for the start of a chain
}

type RemediationPlan struct {
	Version                   int
	Path, MainConfig, Service string
	Before, After, Backup     string
	Steps                     []RemediationStep
}

var ErrRemediationPlan = errors.New("invalid remediation plan")

// Compile the available actions from the reviewed file and locally selected
// service operation. Every service application depends on successful validation.
func (p *RemediationPlan) Build(change, action string, traffic bool) error {
	p.Steps = nil
	add := func(kind string) { p.Steps = append(p.Steps, RemediationStep{Kind: kind, Requires: len(p.Steps)}) }
	switch change {
	case "save", "rollback", "cleanup", "inspect":
		add(change)
	case "":
	default:
		return ErrRemediationPlan
	}
	switch action {
	case "validate", "reload", "restart":
		add("validate")
		if action != "validate" {
			add(action)
			add("status")
		}
	case "status":
		add("status")
	case "":
	default:
		return ErrRemediationPlan
	}
	if traffic {
		add("verify")
	}
	return p.Validate()
}

func (p RemediationPlan) Validate() error {
	if p.Version < 1 || len(p.Steps) == 0 || len(p.Steps) > 12 || !validTarget(p.Path) {
		return ErrRemediationPlan
	}
	previous := ""
	for i, step := range p.Steps {
		if step.Requires != i {
			return ErrRemediationPlan
		}
		switch step.Kind {
		case "save", "rollback":
			if i != 0 || !validTarget(p.Backup) || p.Path == p.Backup || p.Before == p.After || !validDigest(p.Before) || !validDigest(p.After) {
				return ErrRemediationPlan
			}
		case "cleanup":
			if len(p.Steps) != 1 || !validTarget(p.Backup) || p.Path == p.Backup || !validDigest(p.Before) {
				return ErrRemediationPlan
			}
		case "inspect":
			if i != 0 {
				return ErrRemediationPlan
			}
		case "validate", "reload", "restart", "status":
			if _, err := sshproxy.RemediationCommand(step.Kind, p.Service, p.MainConfig); err != nil {
				return ErrRemediationPlan
			}
			switch step.Kind {
			case "validate":
				if previous != "" && previous != "save" && previous != "rollback" && previous != "inspect" {
					return ErrRemediationPlan
				}
			case "reload", "restart":
				if previous != "validate" || !validDigest(p.After) {
					return ErrRemediationPlan
				}
			case "status":
				if previous != "reload" && previous != "restart" && previous != "" && previous != "inspect" {
					return ErrRemediationPlan
				}
			}
		case "verify":
			if i != len(p.Steps)-1 || previous != "status" && previous != "inspect" && previous != "" {
				return ErrRemediationPlan
			}
		default:
			return ErrRemediationPlan
		}
		previous = step.Kind
	}
	return nil
}

func validDigest(s string) bool {
	return len(s) == 64 && strings.Trim(s, "0123456789abcdef") == ""
}

func validTarget(s string) bool {
	return len(s) > 1 && len(s) <= 4096 && utf8.ValidString(s) && path.IsAbs(s) && path.Clean(s) == s &&
		!strings.ContainsAny(s, "*?[]⟦⟧") && !strings.ContainsFunc(s, unsafeRune)
}

// Prefix returns only the contiguous, approved part of the plan. A checked
// descendant with an unchecked prerequisite can never execute by itself.
func (p RemediationPlan) Prefix(approved []bool) int {
	if len(approved) != len(p.Steps) || p.Validate() != nil {
		return 0
	}
	for i, yes := range approved {
		if !yes {
			return i
		}
	}
	return len(approved)
}
