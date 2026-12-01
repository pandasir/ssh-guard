package desktopui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"ssh-guard/internal/sshproxy"
)

func TestStreamingReplayPauseAndSpeed(t *testing.T) {
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	reader, err := sshproxy.NewCastReader(strings.NewReader("{\"version\":2,\"width\":80,\"height\":24}\n[0,\"o\",\"paused-frame\"]\n[0.4,\"o\",\"next-frame\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	term, err := terminal.New(terminal.Options{Conn: newBlockedReplayConn(), ResizeByConn: true, NoBlink: true, NoExitMessage: true, Scrollback: 4096, ImageLimit: -1, Font: terminal.Font{Size: 13}, Theme: terminal.DarkTheme()})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	rc := &replayController{reader: reader, term: term, paused: true, speed: 1, speedStr: "1x", pauseCh: make(chan struct{}, 1)}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); (&App{}).runReplayLoop(ctx, rc) }()
	time.Sleep(100 * time.Millisecond)
	if strings.Contains(term.Text(), "paused-frame") {
		t.Fatal("frame rendered while paused")
	}
	rc.setSpeedLabel("4x")
	rc.setPaused(false)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("replay did not resume")
	}
	if !strings.Contains(term.Text(), "paused-frame") || !strings.Contains(term.Text(), "next-frame") {
		t.Fatal("replay lost frames")
	}
	_, speed, progress, finished := rc.snapshot()
	if speed != "4x" || progress != 0.4 || !finished {
		t.Fatalf("replay state %q %v %v", speed, progress, finished)
	}
}
