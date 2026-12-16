package sshproxy

import "testing"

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
