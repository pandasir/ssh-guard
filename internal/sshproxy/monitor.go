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

// A foreground monitor and a diagnostic on the same session can share one
// in-flight read. They keep separate baselines, cancellation and permissions.
type monitorRead struct {
	done      chan struct{}
	agent     bool
	command   CommandResult
	submitted bool
	at        time.Time
}

func (s *LiveSession) SampleServer(ctx context.Context, previous ServerStats) (ServerStats, error) {
	if s.ptyJumpMode || s.client == nil {
		return ServerStats{}, ErrMonitorUnavailable
	}
	read, err := s.collectServerStats(ctx, nil)
	if err != nil {
		return ServerStats{}, err
	}
	if read.command.Err != nil {
		return ServerStats{}, read.command.Err
	}
	if read.command.Truncated {
		return ServerStats{}, ErrMonitorUnavailable
	}
	return parseServerStats(read.command.Output, previous, read.at)
}

func (s *LiveSession) collectServerStats(ctx context.Context, validate func() error) (*monitorRead, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		read := s.monitorRead.Load()
		if read == nil {
			read = &monitorRead{done: make(chan struct{}), agent: validate != nil}
			if !s.monitorRead.CompareAndSwap(nil, read) {
				continue
			}
			if read.agent {
				read.command, read.submitted = s.runCheckedCommand(ctx, linuxStatsCommand, ctx, validate)
				s.finishMonitorRead(read)
				return read, nil
			}
			// Opening an SSH channel can outlive cancellation. Keep the slot
			// until it drains and let the caller return without closing the PTY.
			go func() {
				data, err := s.readServerStats(ctx)
				read.command = CommandResult{Output: string(data), Err: err}
				s.finishMonitorRead(read)
			}()
		} else if read.agent && validate != nil {
			return nil, ErrMonitorUnavailable
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-s.done:
			return nil, io.ErrClosedPipe
		case <-read.done:
			if read.agent && (read.command.Err != nil || read.command.Truncated) {
				// A stopped task cannot terminate an independent open monitor.
				continue
			}
			return read, nil
		}
	}
}

func (s *LiveSession) finishMonitorRead(read *monitorRead) {
	read.at = time.Now()
	s.monitorRead.Store(nil)
	close(read.done)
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
		return -1
	}
	return int64(v)
}

func statBytes(raw string) int64 {
	kib := statNumber(raw)
	if kib < 0 || kib > math.MaxInt64/1024 {
		return -1
	}
	return kib * 1024
}

func statFloat(raw string) float64 {
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return -1
	}
	return v
}

func parseServerStats(data string, prev ServerStats, now time.Time) (ServerStats, error) {
	s := ServerStats{Time: now, CPU: -1, ReceivedPerSecond: -1, SentPerSecond: -1}
	available, swapFree := int64(-1), int64(-1)
	var free int64
	var networkPresent, hasMemFree bool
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
				rx, tx := statNumber(fields[1]), statNumber(fields[9])
				if rx < 0 || tx < 0 || rx > math.MaxInt64-s.received || tx > math.MaxInt64-s.sent {
					return ServerStats{}, ErrMonitorUnavailable
				}
				networkPresent = true
				s.received += rx
				s.sent += tx
			}
		case "@mounts":
			if len(fields) < 6 || fields[0] == "tmpfs" || fields[0] == "devtmpfs" || !strings.HasPrefix(fields[5], "/") {
				continue
			}
			total, used := statBytes(fields[1]), statBytes(fields[2])
			if total > 0 && used >= 0 && used <= total && len(s.Disks) < 24 {
				s.Disks = append(s.Disks, DiskUsage{Mount: strings.Join(fields[5:], " "), Total: total, Used: used})
			}
		case "@processes":
			if len(fields) >= 4 && len(s.Processes) < 8 {
				pid, cpu, memory := statNumber(fields[0]), statFloat(fields[1]), statBytes(fields[2])
				if pid > 0 && pid <= math.MaxInt32 && cpu >= 0 && memory >= 0 {
					s.Processes = append(s.Processes, ProcessUsage{PID: int(pid), Name: strings.Join(fields[3:], " "), CPU: cpu, Memory: memory})
				}
			}
		default:
			switch fields[0] {
			case "cpu":
				if len(fields) < 5 || s.cpuTotal != 0 {
					return ServerStats{}, ErrMonitorUnavailable
				}
				// Linux guest times are already included in user/nice.
				for i, raw := range fields[1:min(len(fields), 9)] {
					ticks := statNumber(raw)
					if ticks < 0 || ticks > math.MaxInt64-s.cpuTotal {
						return ServerStats{}, ErrMonitorUnavailable
					}
					s.cpuTotal += ticks
					if i == 3 || i == 4 {
						s.cpuIdle += ticks
					}
				}
			case "uptime":
				s.Uptime = time.Duration(statFloat(fields[1]) * float64(time.Second))
			case "load":
				for i, raw := range fields[1:min(len(fields), 4)] {
					s.Load[i] = max(statFloat(raw), 0)
				}
			case "MemTotal:":
				s.MemoryTotal = statBytes(fields[1])
			case "MemAvailable:":
				available = statBytes(fields[1])
			case "MemFree:", "Buffers:", "Cached:":
				hasMemFree = hasMemFree || fields[0] == "MemFree:"
				value := statBytes(fields[1])
				if value < 0 || value > math.MaxInt64-free {
					return ServerStats{}, ErrMonitorUnavailable
				}
				free += value
			case "SwapTotal:":
				s.SwapTotal = statBytes(fields[1])
			case "SwapFree:":
				swapFree = statBytes(fields[1])
			}
		}
	}
	if s.cpuTotal <= 0 || s.MemoryTotal <= 0 || s.Uptime < 0 || (available < 0 && !hasMemFree) {
		return ServerStats{}, ErrMonitorUnavailable
	}
	if available < 0 {
		available = free
	}
	if swapFree < 0 || swapFree > s.SwapTotal {
		swapFree, s.SwapTotal = 0, 0
	}
	if !networkPresent {
		s.received, s.sent = -1, -1
	}
	s.MemoryUsed = max(s.MemoryTotal-available, 0)
	s.SwapUsed = max(s.SwapTotal-swapFree, 0)
	if !prev.Time.IsZero() && now.After(prev.Time) && prev.Uptime > 0 && s.Uptime >= prev.Uptime {
		total, idle := s.cpuTotal-prev.cpuTotal, s.cpuIdle-prev.cpuIdle
		if total > 0 && idle >= 0 && idle <= total {
			s.CPU = 100 * float64(total-idle) / float64(total)
		}
		seconds := now.Sub(prev.Time).Seconds()
		if prev.sent >= 0 && prev.received >= 0 && s.sent >= prev.sent && s.received >= prev.received {
			s.ReceivedPerSecond = int64(float64(s.received-prev.received) / seconds)
			s.SentPerSecond = int64(float64(s.sent-prev.sent) / seconds)
		}
	}
	return s, nil
}
