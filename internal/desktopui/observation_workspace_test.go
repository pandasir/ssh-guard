package desktopui

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

func observationStatsOutput(n int32) string {
	return fmt.Sprintf("cpu %d 0 0 %d 0 0 0 0\nMemTotal: 8000 kB\nMemAvailable: 80 kB\nSwapTotal: 0 kB\nSwapFree: 0 kB\nuptime 900.0 50.0\nload 0.5 0.4 0.5\n@network\n@mounts\n/dev/root 1000 300 700 30%% /\n@processes\n  25 95.3 256 private-worker\n", n*98, n*2)
}

func TestObservationDraftAuthorizationAndWorkspace(t *testing.T) {
	var remote, models atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		models.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer model.Close()
	server := newTestSSHServer(t, "fixture")
	shell := make(chan string, 1)
	server.shellHandler = func(ch ssh.Channel) { b, _ := io.ReadAll(ch); shell <- string(b) }
	server.execOutput = func(cmd string) string {
		if !strings.Contains(cmd, "/proc/stat") {
			t.Errorf("unapproved check %s", cmd)
		}
		return observationStatsOutput(remote.Add(1))
	}
	a, p := connectedFixture(t, server)
	enableTestAI(t, a, model.URL)
	a.openAIChat(true)
	chat := a.aiChat
	chat.question = "发布后观察十分钟，关注错误率、服务状态和内存"
	a.previewChat(chat)
	if a.observation != nil || chat.preview == "" || chat.request != nil {
		t.Fatal("Ask started a plan")
	}
	a.selectAgentMode(chat, true)
	a.newAgentReview(chat)
	d := a.observation
	if d == nil || !d.form.manual || !d.form.http || !d.form.service || !d.form.resources || d.task != nil {
		t.Fatal("observation intent not reflected", chat.err)
	}
	d.form.scope.Service, d.form.scope.Route = "api-b", "/api/orders"
	a.previewObservation(d)
	if d.review == nil || len(d.review.checks) != 3 || d.review.count != 90 || d.review.scope.Service != "api-b" || models.Load() != 0 || remote.Load() != 0 {
		t.Fatal("preview should stay local", d.err, d.review)
	}
	view := ui.NewTester(a.View, 1250, 860)
	view.Frame()
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if a.aiChat != chat || chat.question == "" || a.observation != nil {
		t.Fatal("cancel lost original draft")
	}
	a.approveObservation(d)
	if d.task != nil || len(a.observations) != 0 {
		t.Fatal("cancelled draft executable")
	}
	a.openObservation(p, "发布后观察十分钟，关注内存", nil)
	d = a.observation
	d.form.consecutive = "1"
	view.Frame()
	saveWorkspaceFrame(t, view, "observation-form.png")
	clickNavigation(t, view, "预览计划")
	if d.review == nil || !view.HasText("授权观察") {
		t.Fatal("no review", view.Texts())
	}
	saveWorkspaceFrame(t, view, "observation-plan.png")
	clickNavigation(t, view, "授权观察")
	a.approveObservation(d)
	task := d.task
	if task == nil || len(a.observations) != 1 {
		t.Fatal("missing observation", d.err)
	}
	waitCond(t, 4*time.Second, func() bool {
		r := task.snapshot(time.Now()).report
		return len(r.Samples) == 1 && r.Samples[0].Status == "success"
	}, "baseline")
	view.Frame()
	clickNavigation(t, view, "标记发布")
	waitCond(t, 4*time.Second, func() bool { return len(task.snapshot(time.Now()).report.Events) == 1 }, "memory alert")
	view.Frame()
	if len(d.toasts) != 1 || remote.Load() != 2 || models.Load() != 0 {
		t.Fatal("duplicate notification or implicit model", d.toasts, remote.Load(), models.Load())
	}
	if r := task.snapshot(time.Now()).report; r.Events[0].Ended.After(r.End) {
		t.Fatal("incident includes future coverage")
	}
	saveWorkspaceFrame(t, view, "observation-report.png")
	clickNavigation(t, view, "收起")
	if a.observation != nil || task.ctx.Err() != nil {
		t.Fatal("hiding stopped the task")
	}
	if _, err := p.conn.Write([]byte("echo active\r")); err != nil {
		t.Fatal(err)
	}
	a.runUI(func() { a.splitTerminalPane(p, p.host.ID, false) })
	waitForDrawer(t, a, "split pane", func() bool { return a.activeSessionTab() != p && a.activeSessionTab().status == "connected" })
	if task.ctx.Err() != nil || task.sources.live[0].conn != p.conn {
		t.Fatal("task followed active pane")
	}
	view.Frame()
	clickNavigation(t, view, "观察任务")
	clickNavigation(t, view, "暂停")
	if !task.snapshot(time.Now()).paused {
		t.Fatal("pause ignored")
	}
	clickNavigation(t, view, "继续")
	clickNavigation(t, view, "停止观察")
	waitCond(t, 3*time.Second, func() bool { return chanReady(task.done) }, "task teardown")
	view.Frame()
	r := task.snapshot(time.Now()).report
	if r.Reason != "stopped" || len(r.Samples) != 2 || len(d.toasts) != 1 || models.Load() != 0 {
		t.Fatal("incomplete local summary", r)
	}
	clickNavigation(t, view, "摘要与导出")
	if !strings.Contains(d.report, "H1") || strings.Contains(d.report, "private-worker") || strings.Contains(d.report, p.host.Address) {
		t.Fatal("invalid local summary", d.report)
	}
	dest := filepath.Join(t.TempDir(), "release.md")
	choose := func() *fleetExport {
		ctx, stop := context.WithCancel(context.Background())
		e := &fleetExport{ctx: ctx, cancel: stop, markdown: d.report}
		d.export = e
		a.observationPathChosen(d, e, dest, nil)
		view.Frame()
		return e
	}
	choose()
	clickNavigation(t, view, "取消导出")
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("cancelled export wrote a file")
	}
	choose()
	clickNavigation(t, view, "确认明文导出")
	waitCond(t, 4*time.Second, func() bool { view.Frame(); return d.export == nil }, "publish Markdown")
	data, err := os.ReadFile(dest)
	if err != nil || string(data) != d.report {
		t.Fatal("wrong exported summary", err, d.err)
	}
	clickNavigation(t, view, "返回")
	clickNavigation(t, view, "关闭任务")
	if !task.snapshot(time.Now()).closed || len(a.observations) != 0 {
		t.Fatal("closed task retained")
	}
	a.runUI(func() { a.closeTabByID(p.id) })
	select {
	case input := <-shell:
		if input != "echo active\r" {
			t.Fatalf("unexpected PTY input %q", input)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("PTY not released")
	}
}

func TestObservationRevokesOnStopLockAndReconnect(t *testing.T) {
	for _, action := range []string{"stop", "lock", "reconnect", "disable"} {
		t.Run(action, func(t *testing.T) {
			ready, release := make(chan struct{}), make(chan struct{})
			resume := sync.OnceFunc(func() { close(release) })
			defer resume()
			var calls atomic.Int32
			server := newTestSSHServer(t, "fixture")
			server.execOutput = func(string) string {
				if calls.Add(1) == 1 {
					close(ready)
				}
				<-release
				return observationStatsOutput(1)
			}
			a, p := connectedFixture(t, server)
			settings := enableTestAI(t, a, "http://127.0.0.1:11434/v1")
			if len(a.observations) != 0 {
				t.Fatal("observation auto-started")
			}
			a.openObservation(p, "观察内存", nil)
			d := a.observation
			a.previewObservation(d)
			a.approveObservation(d)
			task := d.task
			if task == nil {
				t.Fatal(d.err)
			}
			select {
			case <-ready:
			case <-time.After(5 * time.Second):
				t.Fatal("no independent sample")
			}
			switch action {
			case "stop":
				task.stop()
				task.stop()
			case "lock":
				// Polling for observation results must not extend inactivity.
				now := time.Now()
				a.idle = NewIdleGuard(time.Minute, time.Hour)
				a.idle.nowFn = func() time.Time { return now }
				a.idle.Start(nil)
				now = now.Add(2 * time.Minute)
				a.hideObservation()
				ui.NewTester(a.View, 1180, 760).Frame()
				expired, reason := a.idle.CheckNow()
				if !expired {
					t.Fatal("observation touched idle timer")
				}
				a.runUI(func() { a.LockVault(reason) })
			case "reconnect":
				a.runUI(func() { a.reconnectTab(p) })
			case "disable":
				settings.Policy = ai.Disabled
				if err := a.store.SaveAISettings(t.Context(), a.vault, settings, nil, false); err != nil {
					t.Fatal(err)
				}
			}
			resume()
			waitCond(t, 4*time.Second, func() bool { return chanReady(task.done) }, "cancelled task")
			view := ui.NewTester(a.View, 1180, 760)
			view.Frame()
			s := task.snapshot(time.Now())
			if action == "stop" {
				if s.report.Reason != "stopped" || len(s.report.Samples) != 1 || s.report.Samples[0].Status != "cancelled" || s.report.Samples[0].Facts != nil {
					t.Fatal("late reply changed summary", s.report)
				}
			} else if !s.closed || len(s.report.Samples) != 0 || a.observation != nil || len(a.observations) != 0 {
				t.Fatal("observer survived loss of authorization", s)
			}
			if len(s.report.Events) != 0 || calls.Load() != 1 {
				t.Fatal("cancelled work generated more actions")
			}
		})
	}
}

func TestObservationRunbookAndReleaseReview(t *testing.T) {
	a, p := connectedFixture(t, newTestSSHServer(t, "fixture"))
	enableTestAI(t, a, "http://127.0.0.1:11434/v1")
	f := savedMemoryFixture(t, a, p)
	next := f.clone()
	b := &next.Runbooks[0]
	b.DirectoryID = ""
	b.Steps = []ai.RunbookStep{{Check: "log"}, {Check: "service"}}
	b.Verification = "HTTP 502"
	if err := a.saveMemory(f, nil, next, true); err != nil {
		t.Fatal(err)
	}
	a.openAIChat(true)
	a.openHostMemory(p.host, p, nil)
	a.openRunbookObservation(a.hostMemory, *b)
	d := a.observation
	if d == nil || d.sources.memory == nil || !d.form.http || !d.form.service || d.form.scope.Service != "" || d.task != nil {
		t.Fatal("runbook reused old authority or scope")
	}
	d.form.scope.Service, d.form.scope.Route = "api-b", "/orders"
	a.previewObservation(d)
	if d.review == nil {
		t.Fatal(d.err)
	}
	if err := a.store.ClearHostMemory(t.Context(), a.vault, f.row); err != nil {
		t.Fatal(err)
	}
	a.approveObservation(d)
	if d.task != nil {
		t.Fatal("removed runbook approved")
	}
	a.hideObservation()
	audit := store.RemediationAudit{Kind: "reload", TaskID: "release", OperationID: "release-1", HostID: p.host.ID, SessionID: p.conn.liveSession().SessionID(), Step: 1, Version: 1, Service: "nginx", Upstream: "api-b", Port: 8102, Path: "/etc/nginx/nginx.conf", Route: "/api/orders", LogPath: "/var/log/nginx/access.log"}
	if err := a.store.BeginRemediation(t.Context(), p.host, audit); err != nil {
		t.Fatal(err)
	}
	if err := a.store.FinishRemediation(t.Context(), audit.OperationID, "success"); err != nil {
		t.Fatal(err)
	}
	records, err := a.store.ListRemediations(t.Context(), p.host.ID)
	if err != nil || len(records) != 1 {
		t.Fatal(err, records)
	}
	record := records[0]
	a.openObservation(p, "", &record)
	d = a.observation
	if d == nil || !d.useRelease || d.form.scope.Service != "api-b" || d.form.port != "8102" || d.task != nil {
		t.Fatal("release missing")
	}
	a.previewObservation(d)
	if d.review == nil || d.review.release != record.FinishedAt {
		t.Fatal("wrong release time", d.err)
	}
	d.record.FinishedAt = d.record.FinishedAt.Add(-time.Second)
	a.approveObservation(d)
	if d.task != nil {
		t.Fatal("changed release review accepted")
	}
	a.hideObservation()
	a.openObservation(p, "", &record)
	d = a.observation
	a.previewObservation(d)
	a.approveObservation(d)
	if d.task == nil || !d.task.snapshot(time.Now()).report.Release.Equal(record.FinishedAt) {
		t.Fatal("confirmed release not used", d.err)
	}
	d.task.stop()
}

func TestObservationSharesFleetLimitsAndFixedHosts(t *testing.T) {
	var peak, active atomic.Int32
	var busy [6]atomic.Int32
	gate := make(chan struct{})
	allow := sync.OnceFunc(func() { close(gate) })
	defer allow()
	a, targets, revision := fleetRunFixture(t, len(busy), func(i int, cmd string) string {
		if busy[i].Add(1) != 1 {
			t.Error("same host dispatched twice")
		}
		defer busy[i].Add(-1)
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		<-gate
		if cmd == sshproxy.DiagnosticCommand("kernel") {
			return "Linux"
		}
		return observationStatsOutput(1)
	})
	source, err := a.observationSources(append(slices.Clone(targets), targets[0]), revision)
	if err != nil || len(source.targets) != len(targets) {
		t.Fatal("dedup failed", err)
	}
	plan, reason := a.compileObservation(defaultObservationForm("观察内存"), len(targets), time.Time{}, time.Now())
	if reason != "" {
		t.Fatal(reason)
	}
	oneShot := approvedFleetRun(t, a, targets, revision, fleetRunPlan(targets, "kernel"))
	observer := a.newObservationTask(source, *plan, "simultaneous", time.Now())
	a.trackTeardown(observer.run)
	defer observer.close()
	results := startFleetForTest(t, a, t.Context(), oneShot)
	waitCond(t, 6*time.Second, func() bool { return active.Load() == 4 }, "shared host slots")
	allow()
	if got := collectFleetRun(t, results); len(got) != 6 {
		t.Fatal(got)
	}
	waitCond(t, 6*time.Second, func() bool {
		samples := observer.snapshot(time.Now()).report.Samples
		return len(samples) == 6 && !slices.ContainsFunc(samples, func(s ai.ObservationSample) bool { return s.Status == "pending" })
	}, "parallel sampling")
	for _, sample := range observer.snapshot(time.Now()).report.Samples {
		if sample.Status != "success" {
			t.Fatal(sample)
		}
	}
	if peak.Load() != 4 {
		t.Fatal("parallelism", peak.Load())
	}
	newHost := targets[0].host
	newHost.Name = "later member"
	if _, err := testCredentialWriter(t, a).CreateHost(&newHost); err != nil {
		t.Fatal(err)
	}
	if err := a.verifyFleetSources(t.Context(), source); err != nil || len(source.targets) != 6 {
		t.Fatal("membership drift", err)
	}
	changed := targets[0].host
	changed.EncSecretData = "updated"
	if err := testCredentialWriter(t, a).UpdateHost(&changed); err != nil {
		t.Fatal(err)
	}
	waitCond(t, 4*time.Second, func() bool { return chanReady(observer.done) }, "revoke replaced credential")
	if !observer.snapshot(time.Now()).closed {
		t.Fatal("changed credential preserved grant")
	}
}

func TestObservationComparisonRestrictionsAndRemoval(t *testing.T) {
	for _, restricted := range []bool{true, false} {
		t.Run(fmt.Sprint(restricted), func(t *testing.T) {
			a, p, calls := agentDiskFixture(t)
			other := p.host
			other.Name = "reference"
			id, err := testCredentialWriter(t, a).CreateHost(&other)
			if err != nil {
				t.Fatal(err)
			}
			pin, err := a.store.GetKnownHost(p.host.ID)
			if err != nil {
				t.Fatal(err)
			}
			pin.HostID = id
			if err := a.store.UpsertKnownHost(pin); err != nil {
				t.Fatal(err)
			}
			settings := enableTestAI(t, a, "https://model.example/v1")
			if restricted {
				settings.Hosts[id] = ai.LocalOnly
				if err := a.store.SaveAISettings(t.Context(), a.vault, settings, nil, false); err != nil {
					t.Fatal(err)
				}
			}
			if err := a.loadHosts(); err != nil {
				t.Fatal(err)
			}
			a.openInventoryFleet([]int64{p.host.ID, id, id})
			fleet := a.fleet
			if fleet == nil || len(fleet.targets) != 2 {
				t.Fatal("invalid target set")
			}
			fleet.results = []ai.FleetResult{{ID: "E1", Host: "H1", Check: "kernel"}}
			fleet.report = "prior report"
			a.openFleetObservation(fleet)
			a.hideObservation()
			if a.fleet != fleet || fleet.report != "prior report" || fleet.ctx.Err() != nil {
				t.Fatal("cancel erased the one-time report")
			}
			a.openFleetObservation(fleet)
			d := a.observation
			for _, target := range d.sources.targets {
				if target.host.ID == p.host.ID {
					d.host = target.alias
				}
			}
			now := time.Now()
			report := ai.ObservationReport{Start: now.Add(-time.Minute), End: now, Checks: []string{"resources"}, Hosts: slices.Clone(fleet.hosts)}
			report.Samples = []ai.ObservationSample{{ID: "E1", Host: d.host, Check: "resources", Start: report.Start, End: now, At: now, Status: "success", Facts: map[string]int64{"cpu_percent": 91}}}
			d.task = a.newObservationTask(d.sources, observationPlan{duration: time.Minute}, "handoff", now)
			a.observations = append(a.observations, d)
			d.selected = "E1"
			a.investigateObservation(d, report)
			chat := a.aiChat
			if chat == nil || len(chat.attachments.items) != 1 || chat.request != nil || p.agent != nil {
				t.Fatal("handoff skipped review")
			}
			a.newAgentReview(chat)
			if restricted {
				if chat.review != nil || chat.err == "" || chat.preview != "" {
					t.Fatal("remote model could receive restricted evidence")
				}
				chat.attachments = aiAttachments{}
				a.newAgentReview(chat)
				if chat.review == nil || chat.comparison != nil || strings.Contains(chat.preview, "91%") {
					t.Fatal("cannot continue with local source only", chat.err)
				}
			} else {
				if chat.review == nil || chat.comparison == nil || chat.review.plan.autoLimit != 0 || !strings.Contains(chat.preview, "91%") {
					t.Fatal("lost provenance", chat.err, chat.preview)
				}
				a.closeObservation(d)
				a.approveAgent(chat)
				if chat.review != nil || chat.preview != "" {
					t.Fatal("closed comparison still eligible")
				}
			}
			if calls.Load() != 0 || p.agent != nil || p.repair != nil || chat.request != nil {
				t.Fatal("unexpected dispatch")
			}
		})
	}
}

func TestObservationPauseMissedGuardAndBudget(t *testing.T) {
	a, p := connectedFixture(t, agentLoadFixture(t))
	cfg := enableTestAI(t, a, "http://127.0.0.1:11434/v1")
	plan, err := a.compileObservation(defaultObservationForm("观察内存"), 1, time.Time{}, time.Now())
	if err != "" {
		t.Fatal(err)
	}
	source, e := a.bindAgent(p, cfg)
	if e != nil {
		t.Fatal(e)
	}
	task := a.newObservationTask(source, *plan, "limited", time.Now())
	defer task.close()
	task.setPaused(true, time.Now())
	a.trackTeardown(task.run)
	waitCond(t, 3*time.Second, func() bool { return len(task.snapshot(time.Now()).report.Samples) == 1 }, "pause gap")
	task.setPaused(false, time.Now())
	late := &observationGuard{expires: time.Now().Add(-time.Second), choice: make(chan bool, 1)}
	task.mu.Lock()
	task.guards = []*observationGuard{late}
	task.mu.Unlock()
	task.answerGuard(late, true)
	if len(late.choice) != 0 {
		t.Fatal("expired approval accepted")
	}
	task.stop()
	<-task.done
	if task.snapshot(time.Now()).report.Samples[0].Status != "paused" {
		t.Fatal("pause gap lost")
	}
	plan.bytes = fleetItemLimit
	small := a.newObservationTask(source, *plan, "small", time.Now())
	a.trackTeardown(small.run)
	waitCond(t, 5*time.Second, func() bool { return chanReady(small.done) }, "budget conclusion")
	s := small.snapshot(time.Now())
	if s.report.Reason != "budget" || s.used < 1 || len(s.report.Samples) != 1 {
		t.Fatal("budget not enforced", s.report)
	}
}

func TestObservationHiddenIncidentLinksToEvidence(t *testing.T) {
	a, d, report := observationModelFixture(t, 1, "http://127.0.0.1:11434/v1")
	a.hideObservation()
	s := report.Samples[0]
	alerts := d.task.alerts.Add(s, ai.ObservationRules{CPU: 25, Consecutive: 1, Recovery: 2})
	if len(alerts) != 1 {
		t.Fatal("missing incident")
	}
	view := ui.NewTester(a.View, 1280, 820)
	view.Frame()
	view.Frame()
	if a.observation != nil || len(d.toasts) != 1 || !view.HasText("查看") {
		t.Fatal("hidden notification not actionable", view.Texts())
	}
	clickNavigation(t, view, "查看")
	view.Frame()
	if a.observation != d || d.selected != s.ID || d.revealed != s.ID || d.host != s.Host || len(d.toasts) != 1 {
		t.Fatal("missed original evidence", view.Texts())
	}
	d.task.stop()
	view.Frame()
	if len(d.toasts) != 1 {
		t.Fatal("unexpected completion reminder")
	}
}

func TestObservationHiddenGuardChoice(t *testing.T) {
	a, p := connectedFixture(t, agentLoadFixture(t))
	enableTestAI(t, a, "http://127.0.0.1:11434/v1")
	if err := a.store.SaveGuardRule(t.Context(), a.vault, store.GuardRule{Name: "review resource checks", Pattern: "/proc/stat", Action: "confirm"}); err != nil {
		t.Fatal(err)
	}
	a.openObservation(p, "观察内存", nil)
	d := a.observation
	a.previewObservation(d)
	a.approveObservation(d)
	a.hideObservation()
	if d.task == nil {
		t.Fatal("no task")
	}
	waitCond(t, 4*time.Second, func() bool { return len(d.task.snapshot(time.Now()).guards) == 1 }, "guard for first slot")
	g := d.task.snapshot(time.Now()).guards[0]
	view := ui.NewTester(a.View, 1240, 780)
	view.Frame()
	view.Frame()
	if a.observation != nil || d.guardNotice != g.id || len(d.toasts) != 1 {
		t.Fatal("guard notice missing or duplicated")
	}
	clickNavigation(t, view, "查看")
	view.Frame()
	clickNavigation(t, view, "仅放行本次")
	d.task.answerGuard(g, true)
	waitCond(t, 4*time.Second, func() bool {
		s := d.task.snapshot(time.Now())
		return len(s.guards) == 0 && len(s.report.Samples) == 1 && s.report.Samples[0].Status == "success"
	}, "one confirmed observation")
	d.task.stop()
	if len(g.choice) != 0 {
		t.Fatal("stale confirmation accepted")
	}
}
