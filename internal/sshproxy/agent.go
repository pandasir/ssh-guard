package sshproxy

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/store"
)

// AgentScope comes from the local scope review. The model can select a
// check by name only. Each nonempty field designates one approved object.
type AgentScope struct {
	Path, Service, Container, LogPath, ConfigPath string
}

type AgentCheck struct {
	Name, Description string // Static fields safe to include in the tool schema.
	Operation         string // Local preview only. May include private object names.
}

var (
	agentServiceName   = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.@-]{0,127}$")
	agentContainerName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$")
)

func AgentChecks(scope AgentScope) ([]AgentCheck, error) {
	if scope.Service != "" && !agentServiceName.MatchString(scope.Service) ||
		scope.Container != "" && !agentContainerName.MatchString(scope.Container) {
		return nil, ErrDiagnosticInvalid
	}
	files, err := agentFileChecks(scope)
	if err != nil {
		return nil, err
	}
	checks := []AgentCheck{
		{Name: "resources", Description: "Compare Linux CPU, memory, swap and network samples. Rates need consecutive samples. Disk percent is the highest sampled mount usage.", Operation: "3 × " + linuxStatsCommand},
		{Name: "processes", Description: "Compare the top CPU process across two samples. CPU is the lifetime average in tenths of a percent. Top repeated means the same PID and name ranked first twice.", Operation: "2 × " + linuxStatsCommand},
	}
	if scope.Service != "" {
		checks = append(checks, AgentCheck{Name: "service", Description: "Check the approved systemd service, restarts and its main process TCP listener.", Operation: agentServiceCommand(scope.Service)})
	}
	if scope.Container != "" {
		checks = append(checks, AgentCheck{Name: "container", Description: "Check one local Docker container's state, restarts, TCP mapping, memory limit (zero means unlimited) and resource use. CPU is in tenths of a percent.", Operation: agentContainerCommand(scope.Container)})
	}
	return append(checks, files...), nil
}

// PrepareAgentCheck never opens a channel. RunDiagnostic also requires the
// original interactive session and repeats this preflight before submission.
func PrepareAgentCheck(ctx context.Context, st *store.Store, vault *crypto.Vault, host store.Host, scope AgentScope, name string) (*ScriptPlan, error) {
	checks, err := AgentChecks(scope)
	if err != nil {
		return nil, err
	}
	for _, check := range checks {
		if check.Name != name {
			continue
		}
		var command string
		switch name {
		case "resources", "processes":
			command = linuxStatsCommand
		case "service", "container":
			command = check.Operation
		default:
			command = agentFileCommand(name)
		}
		return prepareDiagnostic(ctx, st, vault, host, name, command, &scope)
	}
	return nil, ErrDiagnosticUnavailable
}

func (s *LiveSession) runAgentCheck(ctx context.Context, scope AgentScope, name, command string, validate func() error) (DiagnosticResult, bool) {
	switch name {
	case "resources", "processes":
		return s.runAgentSamples(ctx, name, validate)
	case "service", "container":
		cmd, submitted := s.runCheckedCommand(ctx, command, ctx, validate)
		deadline, _ := ctx.Deadline()
		result := diagnosticOutcome(ctx, deadline, cmd, submitted)
		if cmd.Truncated || result.Status != "success" {
			// An unparsed CLI error may quote arguments or private configuration.
			result.Output = ""
			return result, submitted
		}
		return agentInstanceResult(scope, name, cmd.Output), submitted
	default:
		return s.runAgentFileCheck(ctx, scope, name, validate)
	}
}

type agentFact struct {
	name     string
	min, max int64
}

// Approval and serialization use the same per-tool domains. Never put a
// user-controlled string, PID or unrecognized metric into the shared fields.
var agentFacts = map[string][]agentFact{
	"resources": {
		{"samples", 1, 3}, {"cpu_percent", 0, 100}, {"previous_cpu_percent", 0, 100},
		{"memory_percent", 0, 100}, {"swap_percent", 0, 100}, {"disk_percent", 0, 100},
		{"rx_bytes_sec", 0, 1 << 50}, {"tx_bytes_sec", 0, 1 << 50},
	},
	"processes": {
		{"samples", 1, 2}, {"top_cpu_tenths", 0, 10000000}, {"top_memory_bytes", 0, 1 << 60}, {"top_repeated", 0, 1},
	},
	"service": {
		{"service_active", 0, 1}, {"instance_match", 0, 1}, {"listen_port", 1, 65535},
		{"restarts", 0, 1<<32 - 1}, {"started_unix", 1, 253402300799},
	},
	"container": {
		{"container_running", 0, 1}, {"container_port", 1, 65535}, {"published_port", 1, 65535},
		{"restarts", 0, 1<<32 - 1}, {"started_unix", 1, 253402300799},
		{"cpu_tenths", 0, 10000000}, {"memory_bytes", 0, 1 << 60},
		{"memory_limit_bytes", 0, 1 << 60}, {"auto_restart", 0, 1},
	},
	"filesystem": {{"disk_percent", 0, 100}, {"inode_percent", 0, 100}, {"inode_free", 0, 1 << 60}},
	"directory":  {{"files", 0, 1 << 30}, {"bytes", 0, 1 << 60}, {"partial", 0, 1}},
	"log":        {{"http_502", 0, MaxDiagnosticOutputBytes}, {"upstream_port", 1, 65535}, {"first_502_unix", 1, 253402300799}, {"instance_match", 0, 1}, {"partial", 0, 1}},
	"config":     {{"config_port", 1, 65535}, {"instance_match", 0, 1}, {"partial", 0, 1}},
}

func AgentFactAllowed(check, key string, value int64) bool {
	for _, field := range agentFacts[check] {
		if field.name == key {
			return value >= field.min && value <= field.max
		}
	}
	return false
}

func AgentFieldNames(check string) []string {
	fields := make([]string, 0, len(agentFacts[check]))
	for _, f := range agentFacts[check] {
		fields = append(fields, f.name)
	}
	return fields
}

func AgentFactFields(check string) string {
	var fields []string
	for _, field := range agentFacts[check] {
		fields = append(fields, fmt.Sprintf("%s %d–%d", field.name, field.min, field.max))
	}
	return strings.Join(fields, ", ")
}
