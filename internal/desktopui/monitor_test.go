package desktopui

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

// Release the simulated SSH response once the foreground reader is actually
// waiting on the in-flight request. This avoids a timing-dependent sleep.
type monitorWaitContext struct {
	context.Context
	release func()
}

func (ctx monitorWaitContext) Done() <-chan struct{} {
	ctx.release()
	return ctx.Context.Done()
}

func connectedFixture(t *testing.T, server *testSSHServer) (*App, *SessionTab) {
	t.Helper()
	app := newUnlockedTestApp(t)
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	app.dialConnFn = server.dial
	app.openAddHostModal()
	app.hostModal.name, app.hostModal.address = "worker", "127.0.0.1"
	app.hostModal.username, app.hostModal.port = "ops", "22"
	app.hostModal.authType, app.hostModal.password = store.AuthPassword, "fixture"
	app.saveHostForm()
	if len(app.hosts) != 1 {
		t.Fatal(app.hostModal.errMsg)
	}
	id := app.hosts[0].ID
	if err := app.store.UpsertKnownHost(&store.KnownHost{HostID: id, KeyType: server.pubKey.Type(), Fingerprint: ssh.FingerprintSHA256(server.pubKey), PublicKeyBase64: base64.StdEncoding.EncodeToString(server.pubKey.Marshal())}); err != nil {
		t.Fatal(err)
	}
	app.runUI(func() { app.connectHost(id) })
	waitForDrawer(t, app, "fixture shell", func() bool { return app.activeSessionTab().status == "connected" })
	return app, app.activeSessionTab()
}

func TestMonitorFileDrawerFocus(t *testing.T) {
	app, tab := connectedFixture(t, newTestSSHServer(t, "fixture"))
	_, _, files := transferPanelFixture()
	app.runUI(func() {
		files.live = tab.conn.liveSession()
		tab.remoteFiles = files
	})
	view := ui.NewTester(app.View, 960, 640)
	clickNavigation(t, view, "a.txt")
	if !view.Focused("文件列表") {
		t.Fatal("file selection did not focus the list")
	}
	clickNavigation(t, view, "资源监控")
	if app.monitor == nil || !view.Focused("Terminal") || files.keyboardFocused() {
		t.Fatal("monitor toggle did not return input to the terminal")
	}
	clickNavigation(t, view, "远程文件")
	if app.monitor != nil || !view.Focused("Terminal") || tab.remoteFiles != files || files.selectedName != "a.txt" {
		t.Fatal("returning to the file drawer lost selection or terminal focus")
	}
	clickNavigation(t, view, "资源监控")
	clickNavigation(t, view, "关闭资源监控")
	if app.monitor != nil || !view.Focused("Terminal") || !view.HasText("a.txt") {
		t.Fatal("closing the monitor did not restore terminal input and the file drawer")
	}
}

func TestMonitorReadsActiveLinuxChannelOnly(t *testing.T) {
	server := newTestSSHServer(t, "fixture")
	var polls atomic.Int32
	var holdNext atomic.Bool
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	server.execOutput = func(command string) string {
		if !strings.Contains(command, "/proc/stat") || strings.Contains(command, "fixture") {
			t.Error("unexpected monitor request")
		}
		n := polls.Add(1)
		if holdNext.CompareAndSwap(true, false) {
			close(started)
			<-release
		}
		return fmt.Sprintf(`cpu %d 0 0 %d 0 0 0 0 100 100
MemTotal: 8000 kB
MemAvailable: 3000 kB
SwapTotal: 500 kB
SwapFree: 400 kB
uptime 986.1 34
load 0.7 0.5 0.2 1/322 123
@network
  eth0: %d 0 0 0 0 0 0 0 %d 0 0 0 0 0 0 0
@mounts
/dev/sda 2000 900 1100 45%% /srv/data
@processes
  22 10.4 512 nginx
`, n*20, n*80, n*8000, n*2000)
	}
	app, tab := connectedFixture(t, server)
	enableTestAI(t, app, "http://127.0.0.1:11434/v1")
	if polls.Load() != 0 {
		t.Fatal("monitor started without request")
	}
	view := ui.NewTester(app.View, 960, 640)
	view.Frame()
	clickNavigation(t, view, "资源监控")
	waitForDrawer(t, app, "Linux usage", func() bool { return app.monitor != nil && app.monitor.sample.CPU == 20 })
	view.Frame()
	app.runUI(func() {
		s := app.monitor.sample
		if s.MemoryUsed != 5000*1024 || s.SwapUsed != 100*1024 || s.Load[2] != 0.2 || s.SentPerSecond <= 0 || s.ReceivedPerSecond <= s.SentPerSecond || len(s.Disks) != 1 || len(s.Processes) != 1 {
			t.Errorf("invalid sample: %+v", s)
		}
		history := app.monitor.history
		if len(history) != 2 || history[0].cpu != -1 || history[1].cpu != s.CPU || history[1].received != float64(s.ReceivedPerSecond) || history[1].sent != float64(s.SentPerSecond) {
			t.Errorf("chart does not match the sampled counters: %+v", history)
		}
	})
	if !view.HasText("nginx") || !view.HasText("/srv/data") {
		t.Fatalf("missing metrics: %v", view.Texts())
	}
	saveWorkspaceFrame(t, view, "monitor.png")
	// Reuse the active display without waiting for additional network polls.
	app.runUI(func() {
		sample := app.monitor.sample
		sample.CPU = 98
		for range 2 {
			sample.Time = sample.Time.Add(time.Nanosecond)
			app.monitor.record(sample)
		}
	})
	view.Frame()
	if !view.HasText("排查 CPU 高占用") || !view.Focused("Terminal") || app.aiChat != nil {
		t.Fatal("missing local monitor action or stolen focus", view.Texts())
	}
	clickNavigation(t, view, "排查 CPU 高占用")
	view.Frame()
	if d := app.aiChat; d == nil || !d.diagnose || !view.Focused("输入问题") || len(d.attachments.items) != 1 || strings.Count(d.attachments.items[0].text, "98.0%") != 2 || d.request != nil || tab.agent != nil || polls.Load() != 2 {
		t.Fatal("wrong monitor evidence or a new request on opening", view.Texts())
	}
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if view.HasText("排查 CPU 高占用") || app.monitor == nil || !view.Focused("Terminal") {
		t.Fatal("duplicate hint or lost monitor", view.Texts())
	}
	clickNavigation(t, view, "暂停采样")
	if app.monitor.alerts != [2]monitorAlert{} {
		t.Fatal("pause retained monitor hints")
	}
	priorCount := len(app.monitor.history)
	before := polls.Load()
	time.Sleep(monitorInterval + 100*time.Millisecond)
	if polls.Load() != before {
		t.Fatal("monitor requested data while paused")
	}
	// An explicitly approved sample series remains independent of the paused
	// panel. A concurrent foreground read shares its sample and detects reboot.
	live := tab.conn.liveSession()
	cfg := sshproxy.BridgeConfig{Store: app.store, Vault: app.vault, Host: &tab.host}
	plan, err := sshproxy.PrepareAgentCheck(t.Context(), cfg.Store, cfg.Vault, tab.host, sshproxy.AgentScope{}, "processes")
	if err != nil {
		t.Fatal(err)
	}
	approval := sshproxy.DiagnosticApproval{TaskID: "monitor-test", OperationID: "process-ranking", SessionID: live.SessionID(),
		Step: 1, Attempt: 1, Version: 1, Expires: time.Now().Add(10 * time.Second), Validate: func(ctx context.Context) error { return ctx.Err() }}
	holdNext.Store(true)
	done := make(chan sshproxy.DiagnosticResult, 1)
	go func() { done <- plan.RunDiagnostic(t.Context(), cfg, live, approval) }()
	select {
	case <-started:
	case result := <-done:
		t.Fatalf("no agent sample: %+v", result)
	case <-time.After(3 * time.Second):
		t.Fatal("agent sample did not start")
	}
	previous := sshproxy.ServerStats{Time: time.Now().Add(-time.Minute), Uptime: 2 * time.Hour}
	sample, err := live.SampleServer(monitorWaitContext{t.Context(), unblock}, previous)
	if err != nil || sample.CPU >= 0 || sample.ReceivedPerSecond >= 0 || sample.SentPerSecond >= 0 {
		t.Fatalf("reboot did not reset shared counters: %+v, %v", sample, err)
	}
	if result := <-done; result.Status != "success" || result.Facts["top_repeated"] != 1 || polls.Load() != before+2 {
		t.Fatalf("invalid concurrent ranking: %+v (polls=%d)", result, polls.Load()-before)
	}
	clickNavigation(t, view, "恢复采样")
	waitForDrawer(t, app, "new baseline after resume", func() bool {
		return app.monitor != nil && len(app.monitor.history) > priorCount
	})
	app.runUI(func() {
		if point := app.monitor.history[priorCount]; point.cpu >= 0 || point.received >= 0 || point.sent >= 0 {
			t.Errorf("chart bridged a pause with stale counter deltas: %+v", point)
		}
		app.addWorkspaceTab(&SessionTab{id: 100, kind: tabKindLocal})
		if app.monitor != nil || tab.conn.liveSession() == nil {
			t.Error("pane switch leaked monitor or disconnected shell")
		}
		app.focusTerminalPane(tab)
		app.toggleMonitor(tab)
		app.LockVault("test")
		if app.monitor != nil {
			t.Error("monitor survived lock")
		}
	})
}

func TestMonitorRollingChart(t *testing.T) {
	panel := &monitorPanel{}
	start := time.Unix(1000, 0)
	for i := range 40 {
		sample := sshproxy.ServerStats{
			Time: start.Add(time.Duration(i) * monitorInterval), Uptime: time.Hour,
			CPU: float64(12 + i*7%24), Load: [3]float64{0.32, 0.48, 0.41},
			ReceivedPerSecond: int64(200+i*43%357) * 1024, SentPerSecond: int64(50+i*19%90) * 1024,
			MemoryUsed: 7 << 30, MemoryTotal: 16 << 30,
			Disks:     []sshproxy.DiskUsage{{Mount: "/", Used: 48 << 30, Total: 120 << 30}},
			Processes: []sshproxy.ProcessUsage{{PID: 1, Name: "api", CPU: 12.8, Memory: 1420 << 20}},
		}
		panel.record(sample)
	}
	if len(panel.history) != int(monitorWindow/monitorInterval)+1 || panel.sample.Time.Sub(panel.history[0].at) != monitorWindow {
		t.Fatalf("expected only the last minute of samples, got %v", panel.history)
	}
	app := &App{monitor: panel, lang: LangEn}
	view := ui.NewTester(app.renderMonitor, 280, 640)
	view.Frame()
	if !view.HasText("Resource Monitor") || !view.HasText("Network") || !view.HasText("api") {
		t.Fatalf("missing narrow monitor metrics: %v", view.Texts())
	}
	saveWorkspaceFrame(t, view, "monitor-history.png")
	panel.record(sshproxy.ServerStats{Time: panel.sample.Time.Add(monitorInterval), Uptime: time.Second, CPU: -1, ReceivedPerSecond: -1, SentPerSecond: -1})
	if len(panel.history) != 1 || monitorRate(-1) != "—" || monitorRate(0) != "0 B/s" {
		t.Fatal("a new boot must discard previous samples and distinguish unavailable rates from zero")
	}
}
