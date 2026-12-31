package sshproxy

import (
	"context"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// One fixed, read-only command on an independent channel. No terminal input,
// installation, user strings, process arguments or environment values.
const linuxStatsCommand = `sh -c '
export LC_ALL=C
test -r /proc/stat && test -r /proc/meminfo || exit 64
head -n 1 /proc/stat
cat /proc/meminfo
echo uptime $(cat /proc/uptime)
echo load $(cat /proc/loadavg)
echo @network
cat /proc/net/dev
echo @mounts
df -Pkl 2>/dev/null | head -n 128
echo @processes
ps -eo pid=,pcpu=,rss=,comm= --sort=-pcpu 2>/dev/null | head -n 8
'`

type DiskUsage struct {
	Mount       string
	Used, Total int64
}

type ProcessUsage struct {
	PID    int
	Name   string
	CPU    float64
	Memory int64
}

type ServerStats struct {
	Time                              time.Time
	Uptime                            time.Duration
	Load                              [3]float64
	MemoryUsed, MemoryTotal           int64
	SwapUsed, SwapTotal               int64
	Disks                             []DiskUsage
	Processes                         []ProcessUsage
	CPU                               float64
	ReceivedPerSecond, SentPerSecond  int64
	cpuTotal, cpuIdle, received, sent int64
}

var ErrMonitorUnavailable = errors.New("Linux resource monitoring unavailable")

// SampleServer uses a bounded reply. If the peer stalls while opening the
// channel, let the caller cancel without closing unrelated terminal traffic.
func (s *LiveSession) SampleServer(ctx context.Context, previous ServerStats) (ServerStats, error) {
	if s.ptyJumpMode || s.client == nil || !s.monitorBusy.CompareAndSwap(false, true) {
		return ServerStats{}, ErrMonitorUnavailable
	}
	type result struct {
		sample ServerStats
		err    error
	}
	resultCh := make(chan result, 1)
	go func() {
		data, err := s.readServerStats(ctx)
		var stats ServerStats
		if err == nil {
			stats, err = parseServerStats(string(data), previous, time.Now())
		}
		s.monitorBusy.Store(false)
		resultCh <- result{stats, err}
	}()
	select {
	case <-ctx.Done():
		return ServerStats{}, ctx.Err()
	case <-s.done:
		return ServerStats{}, io.ErrClosedPipe
	case r := <-resultCh:
		return r.sample, r.err
	}
}

func (s *LiveSession) readServerStats(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	channel, err := s.client.NewSession()
	if err != nil {
		return nil, err
	}
	defer channel.Close()
	stop := context.AfterFunc(ctx, func() { _ = channel.Close() })
	defer stop()
	out, err := channel.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if err = channel.Start(linuxStatsCommand); err != nil {
		return nil, err
	}
	const maxBytes = 64 << 10
	data, err := io.ReadAll(io.LimitReader(out, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBytes {
		return nil, ErrMonitorUnavailable
	}
	if err = channel.Wait(); err != nil {
		return nil, ErrMonitorUnavailable
	}
	return data, nil
}

func statNumber(raw string) int64 {
	v, err := strconv.ParseUint(raw, 10, 63)
	if err != nil {
		return 0
	}
	return int64(v)
}

func statFloat(raw string) float64 {
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return v
}

func parseServerStats(data string, prev ServerStats, now time.Time) (ServerStats, error) {
	s := ServerStats{Time: now, CPU: -1, ReceivedPerSecond: -1, SentPerSecond: -1}
	var available, free, swapFree int64
	section := ""
	for line := range strings.SplitSeq(data, "\n") {
		if line == "@network" || line == "@mounts" || line == "@processes" {
			section = line
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch section {
		case "@network":
			if len(fields) >= 17 && fields[0] != "lo:" && strings.HasSuffix(fields[0], ":") {
				s.received += statNumber(fields[1])
				s.sent += statNumber(fields[9])
			}
		case "@mounts":
			if len(fields) < 6 || fields[0] == "tmpfs" || fields[0] == "devtmpfs" || !strings.HasPrefix(fields[5], "/") {
				continue
			}
			total, used := statNumber(fields[1])*1024, statNumber(fields[2])*1024
			if total > 0 && used >= 0 && len(s.Disks) < 24 {
				s.Disks = append(s.Disks, DiskUsage{Mount: strings.Join(fields[5:], " "), Total: total, Used: used})
			}
		case "@processes":
			if len(fields) >= 4 && len(s.Processes) < 8 && statNumber(fields[0]) > 0 {
				s.Processes = append(s.Processes, ProcessUsage{PID: int(statNumber(fields[0])), Name: strings.Join(fields[3:], " "), CPU: statFloat(fields[1]), Memory: statNumber(fields[2]) * 1024})
			}
		default:
			switch fields[0] {
			case "cpu":
				// Linux guest times are already included in user/nice.
				for i, raw := range fields[1:min(len(fields), 9)] {
					ticks := statNumber(raw)
					s.cpuTotal += ticks
					if i == 3 || i == 4 {
						s.cpuIdle += ticks
					}
				}
			case "uptime":
				s.Uptime = time.Duration(statFloat(fields[1]) * float64(time.Second))
			case "load":
				for i, raw := range fields[1:min(len(fields), 4)] {
					s.Load[i] = statFloat(raw)
				}
			case "MemTotal:":
				s.MemoryTotal = statNumber(fields[1]) * 1024
			case "MemAvailable:":
				available = statNumber(fields[1]) * 1024
			case "MemFree:", "Buffers:", "Cached:":
				free += statNumber(fields[1]) * 1024
			case "SwapTotal:":
				s.SwapTotal = statNumber(fields[1]) * 1024
			case "SwapFree:":
				swapFree = statNumber(fields[1]) * 1024
			}
		}
	}
	if s.cpuTotal <= 0 || s.MemoryTotal <= 0 {
		return ServerStats{}, ErrMonitorUnavailable
	}
	if available == 0 {
		available = free
	}
	s.MemoryUsed = max(s.MemoryTotal-available, 0)
	s.SwapUsed = max(s.SwapTotal-swapFree, 0)
	if !prev.Time.IsZero() && now.After(prev.Time) && s.Uptime >= prev.Uptime {
		total, idle := s.cpuTotal-prev.cpuTotal, s.cpuIdle-prev.cpuIdle
		if total > 0 && idle >= 0 && idle <= total {
			s.CPU = 100 * float64(total-idle) / float64(total)
		}
		seconds := now.Sub(prev.Time).Seconds()
		if s.sent >= prev.sent && s.received >= prev.received {
			s.ReceivedPerSecond = int64(float64(s.received-prev.received) / seconds)
			s.SentPerSecond = int64(float64(s.sent-prev.sent) / seconds)
		}
	}
	return s, nil
}
