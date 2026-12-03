package desktopui

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/privatefile"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

func TestStreamingReplayPauseAndSpeed(t *testing.T) {
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	reader, err := sshproxy.NewCastReader(strings.NewReader("{\"version\":2,\"width\":80,\"height\":24}\n[0,\"o\",\"paused-frame\"]\n[1.4,\"o\",\"next-frame\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	term, err := terminal.New(terminal.Options{Conn: newBlockedReplayConn(), ResizeByConn: true, NoBlink: true, NoExitMessage: true, Scrollback: 4096, ImageLimit: -1, Font: terminal.Font{Size: 13}, Theme: terminal.DarkTheme()})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	rc := &replayController{reader: reader, term: term, paused: true, speed: 1, speedStr: "1x", changed: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); (&App{}).runReplayLoop(ctx, rc) }()
	defer func() { cancel(); <-done }()
	time.Sleep(100 * time.Millisecond)
	if strings.Contains(term.Text(), "paused-frame") {
		t.Fatal("frame rendered while paused")
	}
	rc.togglePaused()
	waitCond(t, time.Second, func() bool { return strings.Contains(term.Text(), "paused-frame") }, "first replay frame")
	rc.setSpeedLabel("4x")
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("replay did not apply 4x to the pending frame")
	}
	if !strings.Contains(term.Text(), "paused-frame") || !strings.Contains(term.Text(), "next-frame") {
		t.Fatal("replay lost frames")
	}
	_, speed, progress, finished, replayErr := rc.snapshot()
	if speed != "4x" || progress != 1.4 || !finished || replayErr != nil {
		t.Fatalf("replay state %q %v %v %v", speed, progress, finished, replayErr)
	}
}

func TestNativeEncryptedReplayCompletionCorruptionAndLock(t *testing.T) {
	app, err := NewApp(Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.unlockPass, app.unlockConfirm = "recording-test-password", "recording-test-password"
	app.submitUnlock()

	rec := store.Recording{ID: "encrypted-replay", Format: "encrypted", State: "complete", FilePath: filepath.Join(t.TempDir(), "session.cast.enc")}
	key := bytes.Repeat([]byte{7}, 32)
	rec.EncDEK, err = app.vault.WrapRecordingKey(rec.ID, key)
	if err != nil {
		t.Fatal(err)
	}
	var encrypted bytes.Buffer
	writer, err := crypto.NewRecordingWriter(&encrypted, rec.ID, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("{\"version\":2,\"width\":96,\"height\":28}\n[0,\"o\",\"first frame\"]\n[0.2,\"o\",\"second frame\"]\n")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name      string
		data      []byte
		corrupted bool
	}{
		{name: "complete", data: encrypted.Bytes()},
		{name: "missing footer byte", data: encrypted.Bytes()[:encrypted.Len()-1], corrupted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(rec.FilePath, tc.data, 0600); err != nil {
				t.Fatal(err)
			}
			app.startReplay(rec)
			t.Cleanup(app.stopReplay)
			rc := app.replay
			if rc == nil || rc.width != 96 || rc.height != 28 {
				t.Fatal("encrypted recording did not open at its recorded size")
			}
			select {
			case <-rc.done:
			case <-time.After(3 * time.Second):
				t.Fatal("replay did not finish reading")
			}
			screen := ui.NewTester(app.View, 1280, 820)
			screen.Frame()
			_, _, progress, finished, replayErr := rc.snapshot()
			if tc.corrupted {
				if finished || !errors.Is(replayErr, crypto.ErrInvalidRecording) || !screen.HasText("录像回放失败") {
					t.Fatalf("corrupted replay state: finished=%v error=%v", finished, replayErr)
				}
			} else if !finished || replayErr != nil || progress != 0.2 || !strings.Contains(rc.term.Text(), "second frame") {
				t.Fatalf("complete replay state: finished=%v progress=%v error=%v", finished, progress, replayErr)
			}
		})
	}

	if err := os.WriteFile(rec.FilePath, encrypted.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	app.startReplay(rec)
	if app.replay == nil {
		t.Fatal("could not open recording to test lock cleanup")
	}
	app.replay.togglePaused()
	app.LockVault("test")
	if app.replay != nil || app.replayOpen {
		t.Fatal("vault lock retained replay")
	}
	lock, err := privatefile.TryLock(rec.FilePath + ".lock")
	if err != nil {
		t.Fatalf("vault lock retained recording handle: %v", err)
	}
	lock.Close()

	// Verify Space toggles pause/resume and finished replay offers "重播" restart button.
	app.unlockPass = "recording-test-password"
	app.submitUnlock()
	app.startReplay(rec)
	t.Cleanup(app.stopReplay)
	screen := ui.NewTester(app.View, 1280, 820)
	select {
	case <-app.replay.done:
	case <-time.After(3 * time.Second):
		t.Fatal("replay did not finish")
	}
	screen.Frame()
	if !screen.HasText("重播") {
		t.Fatalf("expected restart button 重播 after replay finished, got %v", screen.Texts())
	}
	prevRC := app.replay
	if err := screen.Click("重播"); err != nil {
		t.Fatal(err)
	}
	screen.Frame()
	if app.replay == nil || app.replay == prevRC {
		t.Fatal("clicking 重播 did not start a fresh replay")
	}
}
