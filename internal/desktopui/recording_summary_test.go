package desktopui

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/crypto"
	"ssh-guard/internal/privatefile"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

const summaryOutput = `{"problem":{"text":"端口占用","id":1},"action":{"text":"重启服务","id":2},"verification":{"text":"已恢复","id":99,"quote":"OK"}}`

func newSummaryApp(t *testing.T, endpoint string, encrypted bool) (*App, store.Recording) {
	t.Helper()
	app := newUnlockedTestApp(t)
	host := store.Host{Name: "summary-host", Address: "192.0.2.14", Username: "test", Port: 22, AuthType: store.AuthPassword, EncSecretDEK: "test-dek", EncSecretData: "test-data"}
	id, err := testCredentialWriter(t, app).CreateHost(&host)
	if err != nil {
		t.Fatal(err)
	}
	enableTestAI(t, app, endpoint)
	dir := t.TempDir()
	source := filepath.Join(dir, "recording.cast")
	rec := store.Recording{ID: "summary-test", HostID: id, HostName: host.Name, StartedAt: time.Now().Add(-100 * time.Second), FilePath: source}
	data := []byte(`{"version":2,"width":80,"height":24,"title":"private"}
[59.9,"o","before\n"]
[60,"o","bind error summary-host\r\n"]
[61,"i","hidden input"]
[70,"o","restart\n"]
[89.999,"o","api_key=private\n"]
[90,"o","after\n"]
`)
	if encrypted {
		rec.FilePath += ".enc"
		key := bytes.Repeat([]byte{7}, 32)
		if err := app.store.CreateEncryptedRecording(t.Context(), app.vault, &rec, key); err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		writer, err := crypto.NewRecordingWriter(&output, rec.ID, key)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		data = output.Bytes()
	} else if err := app.store.CreateRecording(&rec); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rec.FilePath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if encrypted {
		err = app.store.FinishEncryptedRecording(rec.ID, time.Now(), int64(len(data)), true)
	} else {
		err = app.store.FinishRecording(rec.ID, time.Now(), int64(len(data)))
	}
	if err != nil {
		t.Fatal(err)
	}
	app.openRecordingsModal()
	return app, app.recordings[0]
}

func readSummaryForTest(t *testing.T, a *App, d *recordingSummaryDialog) {
	t.Helper()
	a.previewSummary(d)
	waitCond(t, 3*time.Second, func() bool {
		a.pollRecordingSummary(d)
		return d.run == nil || d.run.reading == nil
	}, "recording summary extraction")
}

func recordedSummaryFixture(t *testing.T, viaJump bool) (*App, store.Recording, store.Host) {
	t.Helper()
	app, targets, _ := fleetRunFixture(t, 2, func(int, string) string { return "" })
	host := targets[1].host
	if viaJump {
		host.RouteMode, host.JumpIDs = store.RoutePTYJump, []int64{targets[0].host.ID}
		host.PTYJumpConfig = `{"template":"custom","target_prompt_regex":"WELCOME-NATIVE-GHOSTTY"}`
		if err := testCredentialWriter(t, app).UpdateHost(&host); err != nil {
			t.Fatal(err)
		}
	}
	live, err := sshproxy.DialSession(t.Context(), sshproxy.BridgeConfig{
		Store: app.store, Vault: app.vault, Host: &host, DialConn: app.dialConnFn, RecordingsDir: app.recordingsDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	waitCond(t, 3*time.Second, live.TerminalContextReady, "recording started")
	if _, err := live.Write([]byte("evidence\r")); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(live, make([]byte, len("WELCOME-NATIVE-GHOSTTY\r\nOUT:evidence\r"))); err != nil {
		t.Fatal(err)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	app.openRecordingsModal()
	if len(app.recordings) != 1 || app.recordings[0].SourceTag == "" || app.recordings[0].HostID != host.ID {
		t.Fatal("missing original recording route")
	}
	return app, app.recordings[0], host
}

func TestRecordingSummaryRechecksRecordedEndpoint(t *testing.T) {
	app, rec, host := recordedSummaryFixture(t, false)
	writer := testCredentialWriter(t, app)
	enableTestAI(t, app, "https://model.example/v1")
	app.openRecordingSummary(rec)
	d := app.recordingSummary
	if d == nil {
		t.Fatal("a matching recording should allow remote preview")
	}
	readSummaryForTest(t, app, d)
	if d.run == nil || !strings.Contains(d.run.evidence.Preview, "evidence") || strings.Contains(d.run.evidence.Preview, rec.SourceTag) {
		t.Fatal("missing or unsafe recording preview", d.err)
	}
	changed := host
	changed.Username = "other"
	if err := writer.UpdateHost(&changed); err != nil {
		t.Fatal(err)
	}
	app.sendSummary(d)
	if d.run != nil || d.err == "" {
		t.Fatal("changed login accepted at send")
	}
	if err := writer.UpdateHost(&host); err != nil {
		t.Fatal(err)
	}
	readSummaryForTest(t, app, d)
	run := d.run
	if run == nil {
		t.Fatal(d.err)
	}
	run.markdown, run.path = "# summary", filepath.Join(t.TempDir(), "summary.md")
	app.startSummaryExport(d, run)
	if run.writing == nil {
		t.Fatal("failed to start export", d.err)
	}
	path := run.path
	host.Address = "new-target.example"
	if err := writer.UpdateHost(&host); err != nil {
		t.Fatal(err)
	}
	waitCond(t, 3*time.Second, func() bool { app.pollRecordingSummary(d); return d.run == nil }, "reject changed export source")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("report published after the source changed", err)
	}
	app.openRecordingSummary(rec)
	if app.recordingSummary != nil {
		t.Fatal("reopened production recording under a different endpoint with the same host ID")
	}
}

func TestRecordingSummaryRejectsRemovedRestrictedJump(t *testing.T) {
	app, rec, host := recordedSummaryFixture(t, true)
	settings := enableTestAI(t, app, "https://model.example/v1")
	settings.Hosts[host.JumpIDs[0]] = ai.LocalOnly
	if err := app.store.SaveAISettings(t.Context(), app.vault, settings, nil, false); err != nil {
		t.Fatal(err)
	}
	if _, _, _, reason := app.summarySource(rec); reason == "" {
		t.Fatal("ignored the recorded jump's local-only policy")
	}
	enableTestAI(t, app, "http://127.0.0.1:11434/v1")
	if _, _, _, reason := app.summarySource(rec); reason != "" {
		t.Fatal("matching PTY jump and target rejected", reason)
	}
	host.RouteMode, host.JumpIDs, host.PTYJumpConfig = store.RouteTCPJump, nil, ""
	if err := testCredentialWriter(t, app).UpdateHost(&host); err != nil {
		t.Fatal(err)
	}
	enableTestAI(t, app, "https://model.example/v1")
	app.openRecordingSummary(rec)
	if app.recordingSummary != nil {
		t.Fatal("removed jump made its recording eligible for a remote model")
	}
}

func TestRecordingSummaryLegacyRequiresLocalModel(t *testing.T) {
	for _, encrypted := range []bool{false, true} {
		app, rec := newSummaryApp(t, "https://model.example/v1", encrypted)
		app.openRecordingSummary(rec)
		if app.recordingSummary != nil {
			t.Fatal("legacy recording with unknown route accepted for remote use")
		}
		enableTestAI(t, app, "http://127.0.0.1:11434/v1")
		app.openRecordingSummary(rec)
		if app.recordingSummary == nil {
			t.Fatal("legacy local processing unavailable")
		}
		readSummaryForTest(t, app, app.recordingSummary)
		if app.recordingSummary.run == nil {
			t.Fatal(app.recordingSummary.err)
		}
	}
}

func TestRecordingSummaryReviewAndPrivateExport(t *testing.T) {
	var requests atomic.Int32
	received := make(chan aiTestPayload, 1)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var payload aiTestPayload
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
			return
		}
		received <- payload
		replyAI(w, summaryOutput)
	}))
	defer model.Close()
	app, rec := newSummaryApp(t, model.URL, false)
	view := ui.NewTester(app.View, 960, 640)
	app.lang = LangEn
	view.Frame()
	if box, ok := view.Find("Summary"); !ok || box.X+box.W > 960 {
		t.Fatal("recording action not visible", view.Texts())
	}
	app.lang = LangZhCN
	view.Frame()
	clickNavigation(t, view, "摘要")
	d := app.recordingSummary
	if d == nil {
		t.Fatal("missing summary dialog")
	}
	d.start, d.end = "60", "90"
	view.Frame()
	clickNavigation(t, view, "预览")
	waitCond(t, 3*time.Second, func() bool { view.Frame(); return d.err != "" || d.run != nil && d.run.reading == nil }, "summary preview")
	run := d.run
	if run == nil || d.err != "" || requests.Load() != 0 {
		t.Fatal("request before review or preview error", d.err, view.Texts())
	}
	const want = "[1 · 60s] bind error ⟦HOST_1⟧\n[2 · 70s] restart\n[3 · 89.999s] ⟦REDACTED⟧\n"
	if run.evidence.Preview != want {
		t.Fatal("wrong time range or redaction", run.evidence.Preview)
	}
	lock, err := privatefile.TryLock(rec.FilePath + ".lock")
	if err != nil {
		t.Fatal("reader still locked while waiting for review", err)
	}
	lock.Close()
	clickNavigation(t, view, "生成摘要")
	waitCond(t, 3*time.Second, func() bool { view.Frame(); return run.request == nil }, "summary generation")
	if run.markdown == "" || d.err != "" || requests.Load() != 1 {
		t.Fatal("missing report", d.err, view.Texts())
	}
	payload := <-received
	if len(payload.Messages) != 2 || payload.Messages[1].Content != want {
		t.Fatal("approved evidence changed")
	}
	reviewed := run.markdown
	for _, part := range []string{"[60s, 90s)", "端口占用", "待核实", "[2 · 70s]"} {
		if !strings.Contains(reviewed, part) {
			t.Fatal("missing local evidence", reviewed)
		}
	}
	if strings.Contains(reviewed, "已恢复") || strings.Contains(reviewed, "restart") || strings.Contains(reviewed, rec.FilePath) {
		t.Fatal("invented result or raw data included")
	}
	path := filepath.Join(t.TempDir(), "notes.md")
	run.picking = true
	app.summaryPathChosen(d, run, path, nil)
	view.Frame()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("published before plaintext confirmation")
	}
	clickNavigation(t, view, "确认明文导出")
	waitCond(t, 3*time.Second, func() bool { view.Frame(); return app.recordingSummary == nil }, "summary export")
	if data, err := os.ReadFile(path); err != nil || string(data) != reviewed {
		t.Fatal("export differs from review", err)
	}
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("unsafe permissions", err)
	}
	if d.run != nil || run.markdown != "" || run.evidence.Preview != "" {
		t.Fatal("closed report retained")
	}
}

func TestRecordingSummaryEncryptedBusyCorruptAndPolicy(t *testing.T) {
	var requests atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer model.Close()
	app, rec := newSummaryApp(t, model.URL, true)
	app.openRecordingSummary(rec)
	d := app.recordingSummary
	d.start, d.end = "60", "90"
	lock, err := privatefile.TryLock(rec.FilePath + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	readSummaryForTest(t, app, d)
	if d.run != nil || d.err == "" {
		t.Fatal("busy source read")
	}
	lock.Close()
	readSummaryForTest(t, app, d)
	if d.run == nil || !strings.Contains(d.run.evidence.Preview, "89.999s") || strings.Contains(d.run.evidence.Preview, "after") {
		t.Fatal("encrypted preview missing", d.err)
	}
	settings := enableTestAI(t, app, model.URL)
	app.sendSummary(d)
	if d.run != nil || d.err == "" {
		t.Fatal("accepted changed model revision")
	}
	data, err := os.ReadFile(rec.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	if err := os.WriteFile(rec.FilePath, data, 0600); err != nil {
		t.Fatal(err)
	}
	readSummaryForTest(t, app, d)
	if d.run != nil || d.err == "" {
		t.Fatal("corrupt encrypted end frame ignored")
	}
	settings.Hosts[rec.HostID] = ai.Disabled
	if err := app.store.SaveAISettings(t.Context(), app.vault, settings, nil, false); err != nil {
		t.Fatal(err)
	}
	app.previewSummary(d)
	if d.run != nil || d.err == "" {
		t.Fatal("disabled source accepted")
	}
	if err := app.store.DeleteHost(rec.HostID); err != nil {
		t.Fatal(err)
	}
	app.previewSummary(d)
	if d.run != nil || d.err == "" || requests.Load() != 0 {
		t.Fatal("missing source accepted or local failure reached provider")
	}
}

func TestRecordingSummaryChangingRangeCancelsStream(t *testing.T) {
	var starts, stops atomic.Int32
	model := pendingModel(&starts, &stops)
	defer model.Close()
	app, rec := newSummaryApp(t, model.URL, true)
	app.openRecordingSummary(rec)
	d := app.recordingSummary
	readSummaryForTest(t, app, d)
	run := d.run
	if run == nil {
		t.Fatal(d.err)
	}
	app.sendSummary(d)
	waitCond(t, 3*time.Second, func() bool { return starts.Load() == 1 }, "started summary")
	d.end = "65"
	app.pollRecordingSummary(d)
	waitCond(t, 3*time.Second, func() bool { return stops.Load() == 1 }, "cancelled summary")
	if d.run != nil || run.markdown != "" || run.request != nil || run.evidence.Preview != "" {
		t.Fatal("stale summary usable")
	}
}

func TestRecordingSummaryExportRejectsChangesAndLock(t *testing.T) {
	app, rec := newSummaryApp(t, "http://127.0.0.1:9899/v1", false)
	app.openRecordingSummary(rec)
	d := app.recordingSummary
	readSummaryForTest(t, app, d)
	run := d.run
	if run == nil {
		t.Fatal(d.err)
	}
	run.markdown = "# verified summary"
	run.picking = true
	app.summaryPathChosen(d, run, rec.FilePath, nil)
	if run.path != "" || d.err == "" {
		t.Fatal("source overwrite permitted")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "summary.md")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	run.picking = true
	app.summaryPathChosen(d, run, path, nil)
	if run.original == nil {
		t.Fatal("missing overwrite confirmation")
	}
	app.startSummaryExport(d, run)
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	waitCond(t, 3*time.Second, func() bool { app.pollRecordingSummary(d); return run.writing == nil }, "rejected stale destination")
	if data, err := os.ReadFile(path); err != nil || string(data) != "replacement" || run.path != "" {
		t.Fatal("changed destination replaced")
	}
	run.picking = true
	app.summaryPathChosen(d, run, path, nil)
	app.startSummaryExport(d, run)
	staged := func() bool {
		files, _ := filepath.Glob(filepath.Join(dir, ".ssh-guard-summary-*"))
		return len(files) > 0
	}
	waitCond(t, 3*time.Second, staged, "staged markdown")
	app.LockVault("test")
	if data, err := os.ReadFile(path); err != nil || string(data) != "replacement" || staged() || app.recordingSummary != nil {
		t.Fatal("lock published or retained staging")
	}
	app.summaryPathChosen(d, run, path, nil)
	if run.path != "" {
		t.Fatal("stale dialog callback affected closed review")
	}
}

func TestRecordingSummaryCancelledThenConfirmedOverwrite(t *testing.T) {
	app, rec := newSummaryApp(t, "http://127.0.0.1:9899/v1", false)
	app.openRecordingSummary(rec)
	d := app.recordingSummary
	dir := t.TempDir()
	path := filepath.Join(dir, "summary.md")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, cancel := range []bool{true, false} {
		readSummaryForTest(t, app, d)
		run := d.run
		if run == nil {
			t.Fatal(d.err)
		}
		run.markdown = "# reviewed"
		run.picking = true
		app.summaryPathChosen(d, run, path, nil)
		if run.original == nil {
			t.Fatal("missing original file identity")
		}
		app.startSummaryExport(d, run)
		if cancel {
			d.reset()
			app.awaitTeardowns(time.Second)
			if data, err := os.ReadFile(path); err != nil || string(data) != "keep" {
				t.Fatal("cancellation overwrote original")
			}
		} else {
			waitCond(t, 3*time.Second, func() bool { app.pollRecordingSummary(d); return app.recordingSummary == nil }, "confirmed overwrite")
			if data, err := os.ReadFile(path); err != nil || string(data) != "# reviewed" {
				t.Fatal("wrong Markdown published", err)
			}
		}
		if staged, err := filepath.Glob(filepath.Join(dir, ".ssh-guard-summary-*")); err != nil || len(staged) != 0 {
			t.Fatal("staging file left behind")
		}
	}
}
