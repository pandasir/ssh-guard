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
}
