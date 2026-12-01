package desktopui

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"
)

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
