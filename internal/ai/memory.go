package ai

import (
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"ssh-guard/internal/sshproxy"
)

// Each encrypted document belongs to one verified saved host. It contains
// no session IDs, permissions, commands, raw responses or model messages.
type HostMemory struct {
	Facts    []MemoryFact
	Tasks    []MemoryTask
	Runbooks []Runbook
}

// Policy and origin IDs are ceilings, never grants. The caller also resolves
// the current route and policies before presenting any entry for reuse.
type MemoryMeta struct {
	ID, Project, Source string
	At                  time.Time
	Revision            int64
	Policy              string
	Origin              string
	Route, Groups       []int64
}

type MemoryFact struct {
	MemoryMeta
	Kind, Value string
}

type MemoryTask struct {
	MemoryMeta
	Service, Symptom, Hypothesis, Note, Verification string
	Checks                                           []MemoryCheck
	Actions                                          []MemoryAction
}

type MemoryCheck struct {
	Name, Status string
	Facts        map[string]int64
}

type MemoryAction struct {
	Kind, Status string
}

var ErrMemory = errors.New("invalid host memory")

// These fields are short annotations, not a place to paste a terminal line,
// serialized configuration, or another path without directory confirmation.
var memoryCommand = regexp.MustCompile(`(?i)^(?:sudo|doas|su|sh|bash|zsh|fish|powershell|cmd|eval|exec|export|env|` +
	`ssh|scp|sftp|curl|wget|cat|head|tail|less|echo|printf|rm|mv|cp|ls|cd|find|du|df|grep|sed|awk|chmod|chown|kill|` +
	`systemctl|journalctl|kubectl|python[0-9.]*|git|npm|apt|yum|dnf|brew|reboot|shutdown|passwd|touch|mkdir|whoami|uname|ps|ss|netstat|id)(?:\s|$)|` +
	`^(?:nginx|docker|podman)\s+(?:-|(?:compose\s+)?(?:run|up|down|exec|restart|inspect|logs|start|stop|build|pull|ps)\b)|` +
	`^[+-]{2,}|^\d{4}-\d\d-\d\d[ T]\d\d:`)

func memoryText(value string, limit int) error {
	if value == "" {
		return nil
	}
	if !utf8.ValidString(value) || strings.TrimSpace(value) != value || utf8.RuneCountInString(value) > limit {
		return ErrMemory
	}
	if strings.ContainsFunc(value, unsafeRune) || strings.ContainsAny(value, "⟦⟧$\x60|;&<>{}=/\\") || memoryCommand.MatchString(value) {
		return ErrSensitive
	}
	if clean, err := Redact(value, nil); err != nil || clean != value {
		return ErrSensitive
	}
	return nil
}

func (f MemoryFact) validate() error {
	if f.Value == "" {
		return ErrMemory
	}
	switch f.Kind {
	case "environment", "deployment", "convention":
		return memoryText(f.Value, 256)
	case "directory":
		if f.Value != "/" && !validTarget(f.Value) {
			return ErrMemory
		}
		if strings.ContainsAny(f.Value, "$\x60|;&<>{}=\\") || strings.HasSuffix(f.Value, ".bak") || strings.Contains(f.Value, "/.ssh-guard-") {
			return ErrSensitive
		}
		if clean, err := Redact(f.Value, nil); err != nil || clean != f.Value {
			return ErrSensitive
		}
		return nil
	default:
		return ErrMemory
	}
}

func validMemoryStatus(status string) bool {
	switch status {
	case "success", "failed", "unknown", "unverified", "blocked", "cancelled", "timeout", "expired", "unavailable", "invalid", "unauthorized", "skipped", "partial", "audit_incomplete":
		return true
	}
	return false
}

func (a MemoryAction) valid() bool {
	switch a.Kind {
	case "save", "backup", "validate", "reload", "restart", "verify", "rollback", "cleanup", "inspect", "status", "manual":
		return validMemoryStatus(a.Status)
	}
	return false
}

func (c MemoryCheck) valid() bool {
	if len(sshproxy.AgentFieldNames(c.Name)) == 0 || !validMemoryStatus(c.Status) {
		return false
	}
	for key, value := range c.Facts {
		if !sshproxy.AgentFactAllowed(c.Name, key, value) {
			return false
		}
	}
	return true
}

func validMemoryService(service string) bool {
	if service == "" {
		return true
	}
	if clean, err := Redact(service, nil); err != nil || clean != service {
		return false
	}
	_, err := sshproxy.AgentChecks(sshproxy.AgentScope{Service: service})
	return err == nil
}

func (t MemoryTask) validate() error {
	if t.Symptom == "" || !validMemoryStatus(t.Verification) || len(t.Checks)+len(t.Actions) == 0 || len(t.Checks) > 8 {
		return ErrMemory
	}
	if !validMemoryService(t.Service) {
		return ErrSensitive
	}
	if err := memoryText(t.Symptom, 160); err != nil {
		return err
	}
	if err := memoryText(t.Hypothesis, 256); err != nil {
		return err
	}
	if err := memoryText(t.Note, 256); err != nil {
		return err
	}
	for _, c := range t.Checks {
		if !c.valid() {
			return ErrMemory
		}
	}
	var verified string
	for _, a := range t.Actions {
		if !a.valid() {
			return ErrMemory
		}
		if a.Kind == "verify" {
			verified = a.Status
		}
	}
	if verified != "" && verified != t.Verification {
		return ErrMemory
	}
	return nil
}

// Validate checks a complete document before writing and after decoding. A
// deleted directory leaves an unresolved ID so an existing runbook can still
// be reviewed and given a new parameter without reviving the deleted value.
func (m HostMemory) Validate() error {
	seen := make(map[string]bool)
	meta := func(item MemoryMeta) error {
		if !agentIDPattern.MatchString(item.ID) || seen[item.ID] || item.At.IsZero() || item.Revision < 1 ||
			item.Policy != Allow && item.Policy != LocalOnly || item.Origin != "" && !validDigest(item.Origin) ||
			len(item.Route) == 0 || len(item.Route) != len(item.Groups) {
			return ErrMemory
		}
		seen[item.ID] = true
		switch item.Source {
		case "manual", "diagnose", "agent", "task", "runbook":
		default:
			return ErrMemory
		}
		for _, id := range item.Route {
			if id <= 0 {
				return ErrMemory
			}
		}
		for _, id := range item.Groups {
			if id < 0 {
				return ErrMemory
			}
		}
		return memoryText(item.Project, 80)
	}
	for _, f := range m.Facts {
		if err := meta(f.MemoryMeta); err != nil {
			return err
		}
		if err := f.validate(); err != nil {
			return err
		}
	}
	for _, task := range m.Tasks {
		if err := meta(task.MemoryMeta); err != nil {
			return err
		}
		if err := task.validate(); err != nil {
			return err
		}
	}
	for _, book := range m.Runbooks {
		if err := meta(book.MemoryMeta); err != nil {
			return err
		}
		if err := book.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// MemoryCandidate deliberately has no input for the user prompt, model answer,
// live paths, command history or raw tool output. Metrics are copied by value.
func MemoryCandidate(service string, checks []MemoryCheck, actions []MemoryAction) MemoryTask {
	task := MemoryTask{Verification: "unverified"}
	if validMemoryService(service) {
		task.Service = service
	}
	for _, check := range checks {
		if len(sshproxy.AgentFieldNames(check.Name)) == 0 || !validMemoryStatus(check.Status) {
			continue
		}
		clean := MemoryCheck{Name: check.Name, Status: check.Status}
		if check.Status == "success" || check.Status == "partial" {
			clean.Facts = make(map[string]int64)
			for k, v := range check.Facts {
				if sshproxy.AgentFactAllowed(check.Name, k, v) {
					clean.Facts[k] = v
				}
			}
		}
		task.Checks = append(task.Checks, clean)
	}
	for _, action := range actions {
		if !action.valid() {
			continue
		}
		task.Actions = append(task.Actions, action)
		if action.Kind == "verify" {
			task.Verification = action.Status
		}
	}
	task.Symptom = memorySymptom(task.Checks)
	if task.Service != "" && upstreamMismatch(task.Checks) {
		task.Hypothesis = "Nginx upstream port mismatch"
	}
	return task
}

func upstreamMismatch(checks []MemoryCheck) bool {
	byTool := make(map[string]map[string]int64)
	for _, c := range checks {
		delete(byTool, c.Name)
		if c.Status == "success" && c.Facts["instance_match"] == 1 && c.Facts["partial"] == 0 {
			byTool[c.Name] = c.Facts
		}
	}
	log, config, service := byTool["log"], byTool["config"], byTool["service"]
	return log["http_502"] > 0 && log["upstream_port"] > 0 && log["upstream_port"] == config["config_port"] &&
		service["service_active"] == 1 && service["listen_port"] > 0 && service["listen_port"] != config["config_port"] &&
		service["started_unix"] > 0 && service["started_unix"] <= log["first_502_unix"]
}

func memorySymptom(checks []MemoryCheck) string {
	label := ""
	for _, c := range checks {
		switch {
		case c.Facts["http_502"] > 0:
			return "HTTP 502"
		case c.Facts["inode_percent"] >= 90:
			label = "inode"
		case c.Facts["disk_percent"] >= 90:
			label = "Disk"
		case c.Facts["cpu_percent"] >= 90:
			label = "CPU"
		case c.Facts["memory_percent"] >= 90:
			label = "Memory"
		case label == "":
			label = c.Name
		}
	}
	if label == "" {
		return "Service"
	}
	return label
}
