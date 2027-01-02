package sshproxy

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

func agentUnit(name string) string {
	return strings.TrimSuffix(name, ".service") + ".service"
}

// The scope restricts names to a single literal unit. Filter on the server
// so that unrelated listeners, process names and addresses stay there.
func agentServiceCommand(name string) string {
	return `export LC_ALL=C TZ=UTC
unit='` + agentUnit(name) + `'
show_unit() {
    systemctl show --no-pager -p Id -p LoadState -p ActiveState -p MainPID -p NRestarts -p ActiveEnterTimestamp -- "$unit"
}
info=$(show_unit) || exit 127
printf '%s\n' "$info" | grep -Fxq "Id=$unit" || exit 64
pid=$(printf '%s\n' "$info" | sed -n 's/^MainPID=\([1-9][0-9]*\)$/\1/p')
printf '%s\n' "$info"
if [ -n "$pid" ]; then
    ss -H -ltnp 2>/dev/null | awk -v owner=",pid=$pid," 'index($0, owner) { port=$4; sub(/^.*:/,"",port); print "ListenPort=" port }'
    current=$(show_unit) || exit 127
    [ "$current" = "$info" ] || exit 64
fi`
}

// Pin Docker to this host even when the user's default context is remote.
// Select individual fields at the CLI, never full inspect data or arguments.
func agentContainerCommand(name string) string {
	return `export LC_ALL=C
unset DOCKER_CONTEXT DOCKER_HOST DOCKER_TLS_VERIFY DOCKER_CERT_PATH
target='` + name + `'
inspect_target() {
    docker --host unix:///var/run/docker.sock container inspect --format 'Id={{.Id}}
Name={{.Name}}
State={{.State.Status}}
Started={{.State.StartedAt}}
Restarts={{.RestartCount}}
RestartPolicy={{.HostConfig.RestartPolicy.Name}}
MemoryLimit={{.HostConfig.Memory}}
{{range $port,$bindings := .NetworkSettings.Ports}}{{range $bindings}}Mapping={{$port}}:{{.HostPort}}
{{end}}{{end}}' -- "$target"
}
info=$(inspect_target) || exit 127
id=$(printf '%s\n' "$info" | sed -n 's/^Id=\([0-9a-f]\{64\}\)$/\1/p')
[ -n "$id" ] || exit 64
[ "$id" = "$target" ] || printf '%s\n' "$info" | grep -Fxq "Name=/$target" || exit 64
printf '%s\n' "$info"
if printf '%s\n' "$info" | grep -Fxq 'State=running'; then
    docker --host unix:///var/run/docker.sock stats --no-stream --format 'CPU={{.CPUPerc}}
Memory={{.MemUsage}}' -- "$id" 2>/dev/null
    current=$(inspect_target) || exit 127
    [ "$current" = "$info" ] || exit 64
fi`
}

func agentInstanceResult(scope AgentScope, name, data string) DiagnosticResult {
	fields := make(map[string]string)
	var ports []string
	for line := range strings.SplitSeq(data, "\n") {
		if line == "" {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || key == "" {
			return diagnosticFailure("unavailable", ErrDiagnosticUnavailable)
		}
		if key == "ListenPort" && name == "service" || key == "Mapping" && name == "container" {
			if !slices.Contains(ports, value) {
				if len(ports) >= 128 {
					return diagnosticFailure("unavailable", ErrDiagnosticUnavailable)
				}
				ports = append(ports, value)
			}
			continue
		}
		if _, duplicate := fields[key]; duplicate {
			return diagnosticFailure("unavailable", ErrDiagnosticUnavailable)
		}
		fields[key] = value
	}
	if name == "service" {
		return agentServiceResult(scope.Service, fields, ports)
	}
	return agentContainerResult(scope.Container, fields, ports)
}

func agentPort(text string) (int64, bool) {
	port, err := strconv.ParseUint(text, 10, 16)
	return int64(port), err == nil && port > 0
}

func agentInstanceTimes(facts map[string]int64, restarts, started, layout string) string {
	var text strings.Builder
	if count, err := strconv.ParseUint(restarts, 10, 32); err == nil {
		facts["restarts"] = int64(count)
		fmt.Fprintf(&text, "\nrestarts=%d", count)
	}
	if at, err := time.Parse(layout, started); err == nil && at.Unix() > 0 {
		facts["started_unix"] = at.Unix()
		fmt.Fprintf(&text, "\nstarted=%s", at.UTC().Format(time.RFC3339))
	}
	return text.String()
}

func agentServiceResult(name string, fields map[string]string, ports []string) DiagnosticResult {
	if fields["Id"] != agentUnit(name) || fields["LoadState"] != "loaded" {
		return diagnosticFailure("unavailable", ErrDiagnosticUnavailable)
	}
	state := fields["ActiveState"]
	facts := make(map[string]int64)
	switch state {
	case "active":
		facts["service_active"] = 1
	case "inactive", "failed":
		facts["service_active"] = 0
	case "activating", "deactivating", "reloading", "maintenance", "refreshing":
		// A transition does not prove either a healthy or stopped service.
	default:
		return diagnosticFailure("unavailable", ErrDiagnosticUnavailable)
	}
	text := fmt.Sprintf("unit=%s\nstate=%s", fields["Id"], state)
	text += agentInstanceTimes(facts, fields["NRestarts"], fields["ActiveEnterTimestamp"], "Mon 2006-01-02 15:04:05 UTC")
	pid, err := strconv.ParseUint(fields["MainPID"], 10, 32)
	if state == "active" && err == nil && pid > 0 {
		text += fmt.Sprintf("\nmain_pid=%d", pid)
		for _, raw := range ports {
			port, ok := agentPort(raw)
			if !ok {
				return diagnosticFailure("unavailable", ErrDiagnosticUnavailable)
			}
			text += fmt.Sprintf("\nlisten_port=%d", port)
			if len(ports) == 1 {
				facts["listen_port"] = port
				facts["instance_match"] = 1
			}
		}
	}
	if facts["instance_match"] == 0 {
		text += "\nlistener=unverified"
	}
	return DiagnosticResult{CommandResult: CommandResult{Output: text}, Status: "success", Facts: facts}
}

func agentContainerResult(name string, fields map[string]string, mappings []string) DiagnosticResult {
	id := fields["Id"]
	if len(id) != 64 || strings.Trim(id, "0123456789abcdef") != "" || (name != id && fields["Name"] != "/"+name) {
		return diagnosticFailure("unavailable", ErrDiagnosticUnavailable)
	}
	facts := make(map[string]int64)
	state := fields["State"]
	switch state {
	case "running":
		facts["container_running"] = 1
	case "created", "paused", "restarting", "removing", "exited", "dead":
		facts["container_running"] = 0
	default:
		return diagnosticFailure("unavailable", ErrDiagnosticUnavailable)
	}
	text := fmt.Sprintf("container=%s\nstate=%s", name, state)
	text += agentInstanceTimes(facts, fields["Restarts"], fields["Started"], time.RFC3339Nano)
	if limit, err := strconv.ParseInt(fields["MemoryLimit"], 10, 64); err == nil && AgentFactAllowed("container", "memory_limit_bytes", limit) {
		facts["memory_limit_bytes"] = limit
		text += fmt.Sprintf("\nmemory_limit_bytes=%d", limit)
	}
	switch policy := fields["RestartPolicy"]; policy {
	case "always", "unless-stopped", "on-failure":
		facts["auto_restart"] = 1
		text += "\nrestart_policy=" + policy
	case "no":
		facts["auto_restart"] = 0
		text += "\nrestart_policy=no"
	}
	for _, mapping := range mappings {
		inside, outside, tcp := strings.Cut(mapping, "/tcp:")
		if !tcp {
			continue
		}
		containerPort, validContainer := agentPort(inside)
		hostPort, validHost := agentPort(outside)
		if !validContainer || !validHost {
			return diagnosticFailure("unavailable", ErrDiagnosticUnavailable)
		}
		text += fmt.Sprintf("\nTCP %d -> %d", hostPort, containerPort)
		if len(mappings) == 1 && state == "running" {
			facts["container_port"], facts["published_port"] = containerPort, hostPort
		}
	}
	if state == "running" {
		if cpu, ok := strings.CutSuffix(fields["CPU"], "%"); ok {
			if n, err := strconv.ParseFloat(cpu, 64); err == nil && n >= 0 && n <= 1e6 {
				facts["cpu_tenths"] = int64(math.Round(n * 10))
				text += fmt.Sprintf("\ncpu=%.1f%%", n)
			}
		}
		if bytes, ok := agentDockerMemory(fields["Memory"]); ok {
			facts["memory_bytes"] = bytes
			text += fmt.Sprintf("\nmemory_bytes=%d", bytes)
		}
		_, gotCPU := facts["cpu_tenths"]
		_, gotMemory := facts["memory_bytes"]
		if !gotCPU || !gotMemory {
			text += "\nstats=unavailable"
		}
	}
	return DiagnosticResult{CommandResult: CommandResult{Output: text}, Status: "success", Facts: facts}
}

func agentDockerMemory(text string) (int64, bool) {
	used, _, _ := strings.Cut(text, " /")
	for i, suffix := range []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"} {
		if number, ok := strings.CutSuffix(used, suffix); ok {
			value, err := strconv.ParseFloat(number, 64)
			bytes := math.Ldexp(value, 10*(i+1))
			return int64(bytes), err == nil && bytes >= 0 && bytes <= 1<<60
		}
	}
	if number, ok := strings.CutSuffix(used, "B"); ok {
		value, err := strconv.ParseUint(number, 10, 60)
		return int64(value), err == nil
	}
	return 0, false
}
