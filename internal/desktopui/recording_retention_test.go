package desktopui

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func TestDamagedRecordingCleanupRequiresConfirmation(t *testing.T) {
	app, err := NewApp(Options{DataDir: t.TempDir(), SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.unlockPass, app.unlockConfirm = "recording-test-password", "recording-test-password"
	app.submitUnlock()
	app.stopRecordingRecovery()
	ctx := t.Context()
	rec := &store.Recording{ID: "missing-session", FilePath: filepath.Join(app.recordingsDir, "missing-session.cast.enc"), StartedAt: time.Now()}
	if err := app.store.CreateEncryptedRecording(ctx, app.vault, rec, bytes.Repeat([]byte{1}, 32)); err != nil {
		t.Fatal(err)
	}
	if err := sshproxy.RecoverRecordings(ctx, app.store, app.vault, app.recordingsDir); err != nil {
		t.Fatal(err)
	}
	app.openRecordingsModal()
	screen := ui.NewTester(app.View, 1280, 820)
	screen.Frame()
	if !screen.HasText("损坏或缺失") {
		t.Fatal("damaged recording status is missing")
	}
	if err := screen.Click("清理"); err != nil {
		t.Fatal(err)
	}
	if !screen.HasText("确认清理") {
		t.Fatal("cleanup confirmation is missing")
	}
	if err := screen.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if _, err := app.store.GetRecording(rec.ID); err != nil {
		t.Fatalf("cancel removed the recording: %v", err)
	}
	if err := screen.Click("清理"); err != nil {
		t.Fatal(err)
	}
	if err := screen.Click("确认清理"); err != nil {
		t.Fatal(err)
	}
	if _, err := app.store.GetRecording(rec.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("confirmed cleanup retained the recording: %v", err)
	}
}

func TestRecordingRetentionSettings(t *testing.T) {
	app, err := NewApp(Options{DataDir: t.TempDir(), SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.unlockPass, app.unlockConfirm = "recording-test-password", "recording-test-password"
	app.submitUnlock()
	app.openRecordingRetention()
	d := app.recordingRetention
	if d == nil || d.enabled {
		t.Fatal("retention should default disabled")
	}
	screen := ui.NewTester(app.View, 1000, 700)
	screen.Frame()
	if !screen.HasText("录像保留策略") {
		t.Fatal("retention settings not visible")
	}
	d.enabled, d.days, d.maxMiB = true, "bad", "10"
	app.saveRecordingRetention(d)
	if d.err == "" || app.recordingRetention != d {
		t.Fatal("invalid value accepted")
	}
	d.days = "30"
	app.saveRecordingRetention(d)
	if app.recordingRetention != nil {
		t.Fatal("valid setting not saved")
	}
	policy, err := app.store.GetRecordingRetention(context.Background())
	if err != nil || !policy.Enabled || policy.Days != 30 || policy.MaxBytes != 10<<20 {
		t.Fatalf("policy: %+v %v", policy, err)
	}
}
