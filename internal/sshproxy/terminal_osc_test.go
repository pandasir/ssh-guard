package sshproxy

import (
	"bytes"
	"testing"
	"time"
)

func TestOSC133CommandCompletion(t *testing.T) {
	now := time.Date(2026, 12, 5, 11, 0, 0, 0, time.UTC)
	var events []CommandCompletion
	tracker := oscCommandTracker{now: func() time.Time { return now }}
	var osc terminalOSC

	feed := func(s string) {
		osc.feed([]byte(s), func(payload []byte) {
			if ev, ok := tracker.observe(payload); ok {
				events = append(events, ev)
			}
		})
	}

	// Normal command with exit code 0.
	feed("\x1b]133;C\x07")
	now = now.Add(12 * time.Second)
	feed("\x1b]133;D;0\x07")

	// Non-zero exit code with extra key=value parameters and ST terminator.
	feed("\x1b]133;C\x1b\\")
	now = now.Add(25 * time.Second)
	feed("\x1b]133;D;130;aid=42\x1b\\")

	// Command completion without exit code.
	feed("\x1b]133;C\x07")
	now = now.Add(3 * time.Second)
	feed("\x1b]133;D\x07")

	// Prompt reset (133;A) cancels an uncompleted command without emitting.
	feed("\x1b]133;C\x07")
	feed("\x1b]133;A\x07")
	feed("\x1b]133;D;1\x07")

	// Malformed / oversized (> 4 KiB) OSC sequences are ignored safely.
	oversized := "\x1b]133;C\x07\x1b]133;D;" + string(bytes.Repeat([]byte("9"), 5000)) + "\x07"
	feed(oversized)
	feed("\x1b]133;D;notanumber\x07") // still running from oversized's C, yields HasCode=false

	if len(events) != 4 {
		t.Fatalf("expected 4 completion events, got %d: %+v", len(events), events)
	}
	if events[0].Duration != 12*time.Second || !events[0].HasCode || events[0].ExitCode != 0 {
		t.Fatalf("unexpected event[0]: %+v", events[0])
	}
	if events[1].Duration != 25*time.Second || !events[1].HasCode || events[1].ExitCode != 130 {
		t.Fatalf("unexpected event[1]: %+v", events[1])
	}
	if events[2].Duration != 3*time.Second || events[2].HasCode {
		t.Fatalf("unexpected event[2]: %+v", events[2])
	}
	if events[3].HasCode {
		t.Fatalf("expected non-numeric exit code to set HasCode=false, got %+v", events[3])
	}
	feed("\x1b]133;C\x07")
	now = now.Add(2 * time.Second)
	feed("\x1b]133;D;2\x07")
	if len(events) != 5 || events[4].Duration != 2*time.Second || !events[4].HasCode || events[4].ExitCode != 2 {
		t.Fatalf("missing short failure: %+v", events)
	}
	for i, event := range events {
		if event.Sequence != uint64(i+1) {
			t.Fatal("out of order command identities", events)
		}
	}
}

func TestOSC133CommandCompletionRequiresEligibleHistory(t *testing.T) {
	for _, test := range []struct {
		name  string
		alter func(*LiveSession)
	}{
		{"interactive input", func(s *LiveSession) { s.history.input([]byte("response\r"), false) }},
		{"alternate screen", func(s *LiveSession) { s.history.observeOutput([]byte("\x1b[?1049h"), true) }},
		{"new prompt", func(s *LiveSession) { s.observeTerminalOSC([]byte("133;A")) }},
		{"another start", func(s *LiveSession) { s.observeTerminalOSC([]byte("133;C")) }},
		{"disabled", func(s *LiveSession) { s.SetHistoryEnabled(false); s.SetHistoryEnabled(true) }},
		{"authentication", func(s *LiveSession) { s.guardActive.Store(false) }},
		{"unconfirmed exit", func(s *LiveSession) { s.observeTerminalOSC([]byte("133;D;broken")) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := &shellHistory{writes: make(chan historyWrite, 1)}
			h.editor.enabled = true
			s := &LiveSession{history: h, guard: &CommandGuard{}}
			s.guardActive.Store(true)
			s.observeTerminalOSC([]byte("133;A"))
			s.observeTerminalOSC([]byte("133;B"))
			h.input([]byte("uptime\r"), false)
			start := s.observeCommandMarker([]byte("133;C"))
			if start.id == 0 || len(h.writes) != 1 {
				t.Fatal("missing eligible command")
			}
			item := <-h.writes
			item.record.HistoryID = 7
			test.alter(s)
			s.observeTerminalOSC([]byte("133;D;0"))
			if len(s.RecentCommands()) != 0 {
				t.Fatal("exposed untrusted output")
			}
		})
	}
}

func TestCommandBoundaryUsesMergedOffsets(t *testing.T) {
	s := &LiveSession{history: &shellHistory{}, out: newMemStream()}
	_, _ = s.out.Write([]byte("notice"))
	_, _ = s.out.writeMarked([]byte("before-output-prompt"), []commandMarker{{offset: 7, id: 8}, {offset: 14, id: 8, end: true}})
	for _, test := range []struct {
		start uint64
		n     int
		want  int
		id    uint64
		end   bool
	}{
		{0, 4, 4, 0, false}, {4, 20, 9, 8, false}, {13, 20, 7, 8, true}, {20, 6, 6, 0, false},
	} {
		count, id, end := s.CommandBoundary(test.start, test.n)
		if count != test.want || id != test.id || end != test.end {
			t.Fatalf("offset %d: %d, %d, %t", test.start, count, id, end)
		}
	}
	buf := make([]byte, 128)
	n, err := s.Read(buf)
	if err != nil || string(buf[:n]) != "noticebefore-output-prompt" {
		t.Fatal("output bytes modified")
	}
}
