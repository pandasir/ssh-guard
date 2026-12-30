package sshproxy

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func readCastOutput(t *testing.T, reader *CastReader) string {
	t.Helper()
	defer reader.Close()
	var output strings.Builder
	for {
		event, err := reader.Next()
		if err == io.EOF {
			return output.String()
		}
		if err != nil {
			t.Fatal(err)
		}
		output.WriteString(event.Data)
	}
}

func TestLiveSessionRecordsSplitUTF8(t *testing.T) {
	st, vault, host, dir := newTestStoreVaultHost(t, "fixture", false)
	server := newMockSSHServer(t, "fixture", "")
	trustFixtureHost(t, st, host, server.hostPubKey)
	output := bytes.Repeat([]byte("x"), 4095)
	output = append(output, []byte("中文🚀")...)
	server.shellHandler = func(ch ssh.Channel) { _, _ = ch.Write(output) }
	live, err := DialSession(t.Context(), BridgeConfig{Store: st, Vault: vault, Host: host, RecordingsDir: dir, DialConn: server.dial})
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	got := make([]byte, len(output))
	if _, err := io.ReadFull(live, got); err != nil || !bytes.Equal(got, output) {
		t.Fatalf("unexpected live output: %v", err)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	if live.RecordingAvailable() || live.SetRecordingPaused(true) {
		t.Fatal("closed session accepted a recording change")
	}
	rec, err := st.GetRecording(live.SessionID())
	if err != nil {
		t.Fatal(err)
	}
	reader, err := OpenRecordingReader(*rec, vault)
	if err != nil {
		t.Fatal(err)
	}
	if replay := readCastOutput(t, reader); replay != string(output) {
		t.Fatalf("split UTF-8 replay ends with %q", replay[max(0, len(replay)-16):])
	}
}

func TestCastRecorderIndependentUTF8Boundaries(t *testing.T) {
	rec, err := NewCastRecorder(t.TempDir(), "streams", "test", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	stdout, stderr := []byte("中"), []byte("🚀")
	rec.RecordOutput(stdout[:1])
	for _, b := range stderr[:3] {
		rec.recordOutput(castStderr, []byte{b})
	}
	rec.recordOutput(castNotice, []byte("notice"))
	rec.RecordOutput(stdout[1:])
	rec.recordOutput(castStderr, stderr[3:])

	// A partial character must not span a period when capture was paused.
	rec.RecordOutput(stdout[:1])
	rec.setPaused(true)
	rec.RecordOutput([]byte("private"))
	rec.setPaused(false)
	rec.RecordOutput(stdout[1:])
	rec.RecordOutput([]byte{0xe2})
	rec.RecordOutput([]byte("!"))
	rec.RecordOutput([]byte{0xf0, 0x9f})
	if _, err := rec.Close(); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenCastReader(rec.FilePath())
	if err != nil {
		t.Fatal(err)
	}
	if got, want := readCastOutput(t, reader), "notice中🚀����!��"; got != want {
		t.Fatalf("replay = %q, want %q", got, want)
	}
}

func TestLiveSessionRecordingPauseGate(t *testing.T) {
	session := &LiveSession{recorder: &CastRecorder{}}
	session.recordingActive.Store(true)
	if !session.RecordingAvailable() || !session.recordingLive() {
		t.Fatal("expected an active recorder to be available and capturing")
	}
	if !session.SetRecordingPaused(true) {
		t.Fatal("pause should be accepted for an active recorder")
	}
	if !session.RecordingPaused() || session.recordingLive() {
		t.Fatal("paused recorder must stop capturing")
	}
	if !session.RecordingAvailable() {
		t.Fatal("pausing must keep the recorder available for resume")
	}
	if !session.SetRecordingPaused(false) || !session.recordingLive() {
		t.Fatal("resume should restore capture")
	}

	// PTY bastion sessions create the recorder before auto-login completes but
	// only start capturing afterwards; they must not be pausable yet.
	pending := &LiveSession{recorder: &CastRecorder{}}
	if pending.RecordingAvailable() || pending.SetRecordingPaused(true) {
		t.Fatal("recorder without active capture must reject pause requests")
	}

	noRecorder := &LiveSession{}
	noRecorder.recordingActive.Store(true)
	if noRecorder.RecordingAvailable() || noRecorder.SetRecordingPaused(true) || noRecorder.recordingLive() {
		t.Fatal("sessions without a recorder must never capture or pause")
	}
}
