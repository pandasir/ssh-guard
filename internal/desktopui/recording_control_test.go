package desktopui

import (
	"context"
	"encoding/base64"
	"testing"
	"time"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

func TestHostRecordingToggleRoundTrip(t *testing.T) {
	app, err := NewApp(Options{DataDir: t.TempDir(), SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.unlockPass, app.unlockConfirm = "initial-fixture", "initial-fixture"
	app.submitUnlock()

	app.openAddHostModal()
	if !app.hostModal.recordSession {
		t.Fatal("new hosts should record sessions by default")
	}
	app.hostModal.name = "prod"
	app.hostModal.address = "10.0.0.1"
	app.hostModal.username = "ops"
	app.hostModal.port = "22"
	app.hostModal.authType = store.AuthPassword
	app.hostModal.password = "pass123"
	app.hostModal.recordSession = false
	app.saveHostForm()
	if app.hostOpen {
		t.Fatalf("save failed: %s", app.hostModal.errMsg)
	}
	host, err := app.store.GetHost(app.hosts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if !host.RecordingDisabled {
		t.Fatalf("recording opt-out was not saved: %+v", host)
	}

	app.openEditHostModal(*host)
	if app.hostModal.recordSession {
		t.Fatal("edit form should reflect the saved recording opt-out")
	}
	app.hostModal.recordSession = true
	app.saveHostForm()
	if app.hostOpen {
		t.Fatalf("update failed: %s", app.hostModal.errMsg)
	}
	updated, err := app.store.GetHost(host.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.RecordingDisabled {
		t.Fatalf("recording opt-out was not cleared: %+v", updated)
	}
}

func TestRecordingTogglePausesLiveSessionAndSkipsDisabledHost(t *testing.T) {
	if err := terminal.Load(); err != nil {
		t.Skipf("terminal runtime unavailable: %v", err)
	}
	srv := newTestSSHServer(t, "pass123")
	app, err := NewApp(Options{DataDir: t.TempDir(), DialConn: srv.dial})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	defer app.Shutdown()
	app.unlockPass, app.unlockConfirm = "MasterPass!2026", "MasterPass!2026"
	app.submitUnlock()
	if !app.unlocked {
		t.Fatalf("unlock failed: %s", app.unlockErr)
	}

	addHost := func(name string, record bool) int64 {
		t.Helper()
		app.openAddHostModal()
		app.hostModal.name = name
		app.hostModal.address = "127.0.0.1"
		app.hostModal.username = "ops"
		app.hostModal.port = "22"
		app.hostModal.authType = store.AuthPassword
		app.hostModal.password = "pass123"
		app.hostModal.recordSession = record
		app.saveHostForm()
		if app.hostOpen {
			t.Fatalf("save %s: %s", name, app.hostModal.errMsg)
		}
		host := app.hosts[0]
		if err := app.store.UpsertKnownHost(&store.KnownHost{
			HostID:          host.ID,
			KeyType:         srv.pubKey.Type(),
			Fingerprint:     ssh.FingerprintSHA256(srv.pubKey),
			PublicKeyBase64: base64.StdEncoding.EncodeToString(srv.pubKey.Marshal()),
		}); err != nil {
			t.Fatalf("trust %s: %v", name, err)
		}
		return host.ID
	}
	waitConnected := func(index int) *SessionTab {
		t.Helper()
		waitCond(t, 3*time.Second, func() bool {
			app.uiMu.Lock()
			defer app.uiMu.Unlock()
			return len(app.tabs) > index && app.tabs[index].status == "connected" && app.tabs[index].conn.liveSession() != nil
		}, "SSH pane connected")
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		return app.tabs[index]
	}

	recordedHost := addHost("recorded", true)
	app.connectHost(recordedHost)
	pane := waitConnected(0)
	live := pane.conn.liveSession()

	app.uiMu.Lock()
	state := app.computeMenuState()
	app.uiMu.Unlock()
	if !state.canRecord || !state.recordingOn {
		t.Fatalf("menu should offer recording for a live recorded session: %+v", state)
	}
	if !live.RecordingAvailable() || live.RecordingPaused() {
		t.Fatal("live session should start recording")
	}

	if !live.SetRecordingPaused(true) {
		t.Fatal("pausing the live recorder failed")
	}
	app.uiMu.Lock()
	state = app.computeMenuState()
	app.uiMu.Unlock()
	if !state.canRecord || state.recordingOn {
		t.Fatalf("menu should show paused recording: %+v", state)
	}
	tt := ui.NewTester(app.View, 1280, 820)
	tt.Frame()
	if !tt.HasText("录制已暂停") {
		t.Fatalf("expected paused recording indicator, got %q", tt.Texts())
	}

	app.toggleActiveRecording()
	if live.RecordingPaused() {
		t.Fatal("toggle should resume the paused recorder")
	}
	pausePage, err := app.store.ListAuditPage(context.Background(), store.AuditFilter{Event: "RECORDING_PAUSE"}, nil)
	if err != nil || len(pausePage.Entries) != 1 {
		t.Fatalf("pause audit entry missing: entries=%d err=%v", len(pausePage.Entries), err)
	}
	resumePage, err := app.store.ListAuditPage(context.Background(), store.AuditFilter{Event: "RECORDING_RESUME"}, nil)
	if err != nil || len(resumePage.Entries) != 1 {
		t.Fatalf("resume audit entry missing: entries=%d err=%v", len(resumePage.Entries), err)
	}

	// A host with recording turned off must not create a recorder or a recording
	// row, and the opt-out is recorded in the audit trail.
	quietHost := addHost("quiet", false)
	app.connectHost(quietHost)
	quietPane := waitConnected(1)
	quietLive := quietPane.conn.liveSession()
	if quietLive.RecordingAvailable() || quietLive.SetRecordingPaused(true) {
		t.Fatal("recording must stay unavailable for a host with recording disabled")
	}
	recordings, err := app.store.ListRecordings(100)
	if err != nil {
		t.Fatal(err)
	}
	if len(recordings) != 1 {
		t.Fatalf("expected only the recorded host to create a recording, got %d", len(recordings))
	}
	offPage, err := app.store.ListAuditPage(context.Background(), store.AuditFilter{Event: "RECORDING_OFF"}, nil)
	if err != nil || len(offPage.Entries) != 1 {
		t.Fatalf("recording opt-out audit entry missing: entries=%d err=%v", len(offPage.Entries), err)
	}
}
