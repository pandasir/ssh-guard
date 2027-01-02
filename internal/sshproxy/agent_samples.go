package sshproxy

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"
)

// Each tool collects a short series. A single counter snapshot is never a
// CPU rate. Process CPU from ps is a lifetime average, useful for ranking.
func (s *LiveSession) runAgentSamples(ctx context.Context, name string, validate func() error) (DiagnosticResult, bool) {
	count := 3
	if name == "processes" {
		count = 2
	}
	deadline, _ := ctx.Deadline()
	var samples []ServerStats
	var previous ServerStats
	var submitted bool
	remaining := MaxDiagnosticOutputBytes
	for i := 0; i < count; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return diagnosticBeforeExec(ctx, deadline, ctx.Err()), submitted
			case <-time.After(time.Second):
			}
		}
		if err := validate(); err != nil {
			return diagnosticBeforeExec(ctx, deadline, err), submitted
		}
		read, err := s.collectServerStats(ctx, validate)
		if err != nil {
			return diagnosticBeforeExec(ctx, deadline, err), submitted
		}
		submitted = submitted || read.submitted
		if read.command.Err != nil {
			result := diagnosticOutcome(ctx, deadline, read.command, read.submitted)
			result.Output = ""
			return result, submitted
		}
		remaining -= len(read.command.Output)
		if remaining < 0 || read.command.Truncated {
			result := diagnosticFailure("unavailable", ErrDiagnosticUnavailable)
			result.Truncated = true
			return result, submitted
		}
		current, err := parseServerStats(read.command.Output, previous, read.at)
		if err != nil {
			return diagnosticFailure("unavailable", ErrDiagnosticUnavailable), submitted
		}
		if current.Uptime < previous.Uptime || !current.Time.After(previous.Time) {
			samples = nil
		}
		samples = append(samples, current)
		previous = current
	}
	return agentSampleResult(name, samples), submitted
}

func agentSampleResult(name string, samples []ServerStats) DiagnosticResult {
	if len(samples) == 0 {
		return diagnosticFailure("unavailable", ErrDiagnosticUnavailable)
	}
	last := samples[len(samples)-1]
	facts := map[string]int64{"samples": int64(len(samples))}
	var out strings.Builder
	for _, sample := range samples {
		out.WriteString(sample.Time.UTC().Format(time.RFC3339Nano))
		if name == "processes" {
			out.WriteString(" · ps CPU (lifetime average)\n")
			for _, proc := range sample.Processes {
				fmt.Fprintf(&out, "pid=%d %q cpu=%.1f%% rss=%d B\n", proc.PID, proc.Name, proc.CPU, proc.Memory)
			}
			continue
		}
		if sample.CPU >= 0 {
			fmt.Fprintf(&out, " cpu=%.1f%%", sample.CPU)
		}
		fmt.Fprintf(&out, " memory=%d/%d B swap=%d/%d B", sample.MemoryUsed, sample.MemoryTotal, sample.SwapUsed, sample.SwapTotal)
		if sample.ReceivedPerSecond >= 0 && sample.SentPerSecond >= 0 {
			fmt.Fprintf(&out, " rx=%d B/s tx=%d B/s", sample.ReceivedPerSecond, sample.SentPerSecond)
		}
		out.WriteByte('\n')
	}
	if name == "processes" {
		if len(last.Processes) == 0 {
			return diagnosticFailure("unavailable", ErrDiagnosticUnavailable)
		}
		top := last.Processes[0]
		facts["top_cpu_tenths"] = int64(math.Round(top.CPU * 10))
		facts["top_memory_bytes"] = top.Memory
		if len(samples) == 2 && samples[0].Uptime > 0 && len(samples[0].Processes) > 0 {
			first := samples[0].Processes[0]
			facts["top_repeated"] = 0
			if first.PID == top.PID && first.Name == top.Name {
				facts["top_repeated"] = 1
			}
		}
	} else {
		if last.CPU >= 0 {
			facts["cpu_percent"] = int64(math.Round(last.CPU))
			if len(samples) >= 3 && samples[len(samples)-2].CPU >= 0 {
				facts["previous_cpu_percent"] = int64(math.Round(samples[len(samples)-2].CPU))
			}
		}
		if last.MemoryTotal > 0 {
			facts["memory_percent"] = int64(100 * float64(last.MemoryUsed) / float64(last.MemoryTotal))
		}
		if last.SwapTotal > 0 {
			facts["swap_percent"] = int64(100 * float64(last.SwapUsed) / float64(last.SwapTotal))
		}
		if last.ReceivedPerSecond >= 0 && last.SentPerSecond >= 0 {
			facts["rx_bytes_sec"], facts["tx_bytes_sec"] = last.ReceivedPerSecond, last.SentPerSecond
		}
		for _, disk := range last.Disks {
			percent := int64(100 * float64(disk.Used) / float64(disk.Total))
			fmt.Fprintf(&out, "mount=%q used=%d%%\n", disk.Mount, percent)
			facts["disk_percent"] = max(facts["disk_percent"], percent)
		}
	}
	return DiagnosticResult{CommandResult: CommandResult{Output: out.String()}, Status: "success", Facts: facts}
}
