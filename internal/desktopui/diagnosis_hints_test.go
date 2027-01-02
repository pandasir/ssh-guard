package desktopui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

func TestFailedCommandDiagnosis(t *testing.T) {
	var requests, execs atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer model.Close()
	server := newTestSSHServer(t, "fixture")
	shell := make(chan ssh.Channel, 2)
	server.shellHandler = func(ch ssh.Channel) { shell <- ch; io.Copy(io.Discard, ch) }
	server.execOutput = func(string) string { execs.Add(1); return "" }
	app, p := connectedFixture(t, server)
	enableTestAI(t, app, model.URL)
	app.platform = "darwin/arm64"
	view := ui.NewTester(app.View, 1280, 820)
	view.SetClipboard("private clipboard")
	view.Frame()
	live := p.conn.liveSession()
	ch := <-shell
	write := func(text string) {
		t.Helper()
		if _, err := io.WriteString(ch, text); err != nil {
			t.Fatal(err)
		}
	}
	const prompt = "\x1b]133;A\aops$ \x1b]133;B\a"
	write("\r\nprevious output\r\n" + prompt)
	fail := func() {
		t.Helper()
		waitForDrawer(t, app, "prompt", live.SnippetReady)
		if _, err := live.Write([]byte("uptime\r")); err != nil {
			t.Fatal(err)
		}
		write("uptime\r\n\x1b]133;C\acommand denied\r\n\x1b]133;D;7\a" + prompt)
		waitForDrawer(t, app, "short failure", func() bool {
			return p.failedCommand != nil && p.failedCommand.record(p).ID > 0 && strings.Contains(p.term.Text(), "command denied")
		})
	}
	fail()
	view.Frame()
	grid, ok := any(p.term).(interface {
		CommandRow(uint64) (float32, float32, bool)
	})
	if !ok {
		t.Skip("requires the repository MyGo patch")
	}
	record := p.failedCommand.record(p)
	y, height, visible := grid.CommandRow(record.ID)
	button, ok := view.Find("排查失败命令")
	term, _ := view.Find("Terminal")
	if !visible || !ok || button.Y < term.Y+y-1 || button.Y > term.Y+y+height || !view.Focused("Terminal") || app.aiChat != nil {
		t.Fatalf("missing command anchor or stolen focus: %v %v %f %f %v", button, term, y, height, view.Texts())
	}
	write("unrelated later output\r\n")
	waitForDrawer(t, app, "later text", func() bool { return strings.Contains(p.term.Text(), "later output") })
	clickNavigation(t, view, "排查失败命令")
	view.Frame()
	d := app.aiChat
	if d == nil || !d.diagnose || !view.Focused("输入问题") || len(d.attachments.items) != 1 || d.attachments.items[0].commandID != record.ID {
		t.Fatal("missing scoped draft", view.Texts())
	}
	clickNavigation(t, view, "核对排查范围")
	if d.review == nil || !strings.Contains(d.preview, "uptime\n耗时 ") || !strings.Contains(d.preview, "退出码 7\ncommand denied") || strings.Contains(d.preview, "previous output") || strings.Contains(d.preview, "later output") {
		t.Fatal("wrong source", d.preview, d.err)
	}
	clickNavigation(t, view, "返回")
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if app.aiChat != nil || !view.Focused("Terminal") || view.HasText("排查失败命令") {
		t.Fatal("used command hint returned", view.Texts())
	}

	// Clearing the original anchors must never substitute screen contents.
	app.setLanguage(LangEn)
	fail()
	p.term.ClearScrollback()
	view.Frame()
	view.Key(ui.Super, ui.KeyK)
	view.Type("Diagnose failed command")
	view.Key(0, ui.KeyEnter)
	view.Frame()
	d = app.aiChat
	if d == nil || !d.diagnose || !view.Focused("Ask a question") || len(d.attachments.items) != 1 || !strings.Contains(d.attachments.items[0].text, "exit code 7") || d.attachments.items[0].commandID != 0 || !strings.Contains(d.attachments.err, "manually") {
		t.Fatal("no manual fallback", view.Texts())
	}
	p.term.Feed([]byte("\x1b[H\x1b[2J\x1b[3Jselected failure\r\n"))
	view.Frame()
	term, _ = view.Find("Terminal")
	cols, rows := p.term.Size()
	x := term.X + term.W/float32(cols)*2
	y = term.Y + term.H/float32(rows)*0.65
	view.Press(x, y)
	view.Move(x+70, y)
	view.Release(x+70, y)
	selection := terminalSelection(p.term)
	if strings.TrimSpace(selection) == "" || !strings.Contains("selected failure", selection) {
		t.Fatalf("bad manual selection %q", selection)
	}
	clickNavigation(t, view, "Add Context")
	if err := view.ChooseMenuItem("Terminal Selection"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	clickNavigation(t, view, "Review checks")
	if !strings.Contains(d.preview, selection) || strings.Contains(d.preview, "command denied") || strings.Contains(d.preview, "private clipboard") || strings.Contains(d.preview, "later output") {
		t.Fatal("fallback guessed another source", d.preview)
	}
	app.runUI(app.dismissAIChat)
	write("\x1b]133;C\a\x1b]133;D\a" + prompt)
	waitForDrawer(t, app, "unknown completion", func() bool { v, ok := live.LastCommandCompletion(); return ok && !v.HasCode })
	view.Frame()
	if view.HasText("Diagnose failed command") {
		t.Fatal("unknown completion exposed a command action")
	}
	fail()
	old := p.failedCommand
	app.runUI(func() {
		p.authPrompt = &authChallengeDialog{}
		app.diagnoseFailedCommand(p, old)
		if app.aiChat != nil {
			t.Fatal("hint displaced authentication")
		}
		p.authPrompt = nil
		app.reconnectTab(p)
	})
	waitForDrawer(t, app, "new connection", func() bool { return p.status == "connected" && p.conn.liveSession() != live })
	app.runUI(func() { app.diagnoseFailedCommand(p, old) })
	if p.failedCommand != nil || app.aiChat != nil || p.agent != nil || requests.Load() != 0 || execs.Load() != 0 || view.Clipboard() != "private clipboard" {
		t.Fatal("stale approval or unsolicited action", requests.Load(), execs.Load())
	}
}

func TestMonitorAlertContinuity(t *testing.T) {
	app, p := connectedFixture(t, newTestSSHServer(t, "fixture"))
	enableTestAI(t, app, "http://127.0.0.1:11434/v1")
	app.setLanguage(LangEn)
	panel := &monitorPanel{pane: p, live: p.conn.liveSession(), cancel: func() {}}
	app.monitor = panel
	at := time.Now().Add(-time.Second)
	sample := sshproxy.ServerStats{Time: at, Uptime: time.Hour, CPU: 98, MemoryUsed: 9, MemoryTotal: 10}
	panel.record(sample)
	if app.metricHint(panel, alertCPU) || app.metricHint(panel, alertMemory) {
		t.Fatal("first point triggered an alert")
	}
	sample.Time = sample.Time.Add(time.Millisecond)
	panel.record(sample)
	if !app.metricHint(panel, alertCPU) || !app.metricHint(panel, alertMemory) {
		t.Fatal("missing sustained pressure")
	}
	old := panel.alerts[alertCPU].at
	sample.Time = sample.Time.Add(time.Millisecond)
	sample.CPU = -1
	panel.record(sample)
	if app.metricHint(panel, alertCPU) || !app.metricHint(panel, alertMemory) {
		t.Fatal("missing sample did not interrupt just CPU")
	}
	app.diagnoseMetric(panel, alertCPU, old)
	if app.aiChat != nil {
		t.Fatal("stale monitor action opened a draft")
	}
	view := ui.NewTester(app.View, 1280, 820)
	view.Frame()
	clickNavigation(t, view, "Diagnose high memory usage")
	if d := app.aiChat; d == nil || len(d.attachments.items) != 1 || !strings.Contains(d.attachments.items[0].text, "90.0%") || !strings.Contains(d.attachments.items[0].text, sample.Time.Format(time.RFC3339Nano)) {
		t.Fatal("wrong memory evidence", view.Texts())
	}
	app.runUI(app.dismissAIChat)
	sample.Time = sample.Time.Add(time.Millisecond)
	panel.record(sample)
	if app.metricHint(panel, alertMemory) {
		t.Fatal("repeated action for the same incident")
	}
	sample.Time = sample.Time.Add(time.Millisecond)
	sample.MemoryUsed = 4
	panel.record(sample)
	sample.MemoryUsed = 10
	for range 2 {
		sample.Time = sample.Time.Add(time.Millisecond)
		panel.record(sample)
	}
	if !app.metricHint(panel, alertMemory) {
		t.Fatal("second episode suppressed")
	}
	sample.Uptime = time.Second
	sample.Time = sample.Time.Add(time.Millisecond)
	panel.record(sample)
	if app.metricHint(panel, alertMemory) {
		t.Fatal("reboot did not break the chain")
	}
	sample.Time = sample.Time.Add(3 * monitorInterval)
	panel.record(sample)
	if !panel.alerts[alertMemory].previous.IsZero() {
		t.Fatal("sampling gap retained observation")
	}
}
