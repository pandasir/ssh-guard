package sshproxy

import (
	"bytes"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// CommandCompletion describes an OSC 133 command execution lifecycle completion.
type CommandCompletion struct {
	Sequence uint64 // Monotonic within this connection, including commands excluded from history.
	Duration time.Duration
	ExitCode int
	HasCode  bool
}

// A record identifies one acknowledged, history-eligible command. Its output
// stays on the terminal grid. The ID is never reused after a reconnect.
type CommandRecord struct {
	ID          uint64
	HistoryID   int64
	CompletedAt time.Time
	CommandCompletion
}

const commandRecordLimit = 8

var nextCommandID atomic.Uint64

// Offsets refer to bytes in the merged terminal stream, including any stderr
// and local warnings. Only the original terminal reader consumes these marks.
type commandMarker struct {
	id, offset uint64
	end        bool
}

// CommandBoundary shortens a read to the next known OSC terminator. No
// control bytes are inserted, removed or passed to the recording pipeline.
func (s *LiveSession) CommandBoundary(offset uint64, size int) (count int, id uint64, end bool) {
	if s.history == nil || s.out == nil {
		return size, 0, false
	}
	s.out.mu.Lock()
	defer s.out.mu.Unlock()
	for _, mark := range s.out.markers {
		if mark.offset > offset && mark.offset-offset <= uint64(size) {
			return int(mark.offset - offset), mark.id, mark.end
		}
	}
	return size, 0, false
}

func (s *LiveSession) RecentCommands() []CommandRecord {
	h := s.history
	if h == nil || !s.snippetInShell() || s.ptyJumpMode {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.disabled {
		return nil
	}
	var records []CommandRecord
	for _, record := range h.recent {
		if record.HistoryID > 0 {
			records = append(records, *record)
		}
	}
	return records
}

type oscCommandTracker struct {
	mu        sync.Mutex
	running   bool
	startedAt time.Time
	now       func() time.Time
	last      CommandCompletion
	hasLast   bool
}

// LastCommandCompletion also includes short commands that don't trigger a
// desktop notification. The tracker belongs to this exact SSH connection.
func (s *LiveSession) LastCommandCompletion() (CommandCompletion, bool) {
	t := &s.cmdTracker
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.last, t.hasLast
}

func (t *oscCommandTracker) observe(payload []byte) (CommandCompletion, bool) {
	if !bytes.HasPrefix(payload, []byte("133;")) {
		return CommandCompletion{}, false
	}
	command, rest, hasRest := bytes.Cut(payload[4:], []byte(";"))
	if len(command) != 1 {
		return CommandCompletion{}, false
	}
	nowFn := t.now
	if nowFn == nil {
		nowFn = time.Now
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	switch command[0] {
	case 'A':
		t.running = false
		return CommandCompletion{}, false
	case 'C':
		t.running = true
		t.startedAt = nowFn()
		return CommandCompletion{}, false
	case 'D':
		if !t.running {
			return CommandCompletion{}, false
		}
		t.running = false
		dur := nowFn().Sub(t.startedAt)
		if dur < 0 {
			dur = 0
		}
		ev := CommandCompletion{Sequence: t.last.Sequence + 1, Duration: dur}
		if hasRest {
			codeToken, _, _ := bytes.Cut(rest, []byte(";"))
			if len(codeToken) > 0 && len(codeToken) <= 12 {
				if code, err := strconv.Atoi(string(codeToken)); err == nil {
					ev.ExitCode = code
					ev.HasCode = true
				}
			}
		}
		t.last, t.hasLast = ev, true
		return ev, true
	default:
		return CommandCompletion{}, false
	}
}

// terminalOSC observes bounded OSC strings without altering the PTY stream.
// It is used only by the stdout pump of an authenticated session.
type terminalOSC struct {
	state    uint8
	payload  []byte
	overflow bool
	offset   int // first byte after this marker in the current read
}

func (o *terminalOSC) feed(data []byte, emit func([]byte)) {
	const (
		text = iota
		escape
		osc
		oscEscape
		maxOSCBytes = 4096
	)
	for i, b := range data {
		switch o.state {
		case text:
			if b == 0x1b {
				o.state = escape
			}
		case escape:
			switch b {
			case ']':
				o.state = osc
			case 0x1b:
			default:
				o.state = text
			}
		case osc:
			switch b {
			case 0x07:
				if !o.overflow {
					o.offset = i + 1
					emit(o.payload)
				}
				o.state = text
				o.payload, o.overflow = o.payload[:0], false
			case 0x1b:
				o.state = oscEscape
			case 0x18, 0x1a:
				o.state = text
				o.payload, o.overflow = o.payload[:0], false
			default:
				if len(o.payload) == maxOSCBytes {
					o.overflow = true
				} else if !o.overflow {
					o.payload = append(o.payload, b)
				}
			}
		case oscEscape:
			if b == '\\' {
				if !o.overflow {
					o.offset = i + 1
					emit(o.payload)
				}
				o.state = text
				o.payload, o.overflow = o.payload[:0], false
			} else {
				// An escape inside the string invalidates its entire body.
				o.state, o.overflow = osc, true
			}
		}
	}
}
