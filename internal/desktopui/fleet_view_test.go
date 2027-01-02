package desktopui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func diskSample(percent int) string {
	return fmt.Sprintf("Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/root 100 %d %d %d%% /\n", percent, 100-percent, percent)
}

func openSelectedFleet(t *testing.T, app *App, view *ui.Tester) *fleetDialog {
	t.Helper()
	clickNavigation(t, view, "筛选主机")
	if err := view.ChooseMenuItem("多选主机"); err != nil {
		t.Fatal(err)
	}
	clickNavigation(t, view, "全选")
	clickNavigation(t, view, "AI 排障")
	view.Frame()
	if app.fleet == nil || !view.Focused("排障问题") {
		t.Fatal("inventory did not open a focused task", view.Texts())
	}
	return app.fleet
}

func TestFleetBatchScopeAndEvidence(t *testing.T) {
	var dials, executions atomic.Int32
	app, _, _ := fleetRunFixture(t, 3, func(i int, cmd string) string {
		if cmd != "df -h" {
			t.Error("unexpected execution", cmd)
		}
		executions.Add(1)
		return diskSample([]int{9, 96, 50}[i])
	})
	dial := app.dialConnFn
	app.dialConnFn = func(ctx context.Context, addr string) (net.Conn, error) { dials.Add(1); return dial(ctx, addr) }
	if err := app.loadHosts(); err != nil {
		t.Fatal(err)
	}
	view := ui.NewTester(app.View, 960, 640)
	d := openSelectedFleet(t, app, view)
	if len(d.hosts) != 3 || dials.Load() != 0 || executions.Load() != 0 || d.message != nil {
		t.Fatal("opening a task caused work")
	}
	saveWorkspaceFrame(t, view, "fleet-hosts.png")
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if app.fleet != nil || len(app.sidebar.selectedHosts) != 3 {
		t.Fatal("lost selection on dismissal")
	}
	clickNavigation(t, view, "批量执行")
	clickNavigation(t, view, "脚本")
	view.Type("df -h")
	clickNavigation(t, view, "预览执行 (3)")
	s := app.snippets.script
	waitForDrawer(t, app, "batch preflight", func() bool { return !s.preparing })
	view.Frame()
	clickNavigation(t, view, "执行 (3)")
	waitForDrawer(t, app, "batch done", func() bool { return !s.running })
	view.Frame()
	clickNavigation(t, view, "纳入排障 worker-2")
	clickNavigation(t, view, "AI 排障")
	view.Frame()
	d = app.fleet
	if d == nil || len(d.hosts) != 2 || d.script != s || executions.Load() != 3 || dials.Load() != 3 ||
		d.targets[0].host.Name != "worker-1" || d.targets[1].host.Name != "worker-0" {
		t.Fatal("batch scope changed", view.Texts())
	}
	if !view.HasText("96%") || !view.HasText("9%") || d.comparisons[0].Above != 1 || d.comparisons[0].Valid != 2 {
		t.Fatal("bad comparison", view.Texts())
	}
	saveWorkspaceFrame(t, view, "fleet-comparison.png")
	row := d.comparisons[0].Rows[0]
	clickNavigation(t, view, "查看结果 "+row.ID)
	view.Frame()
	if d.line != 2 || !strings.Contains(d.raw, "96%") || d.detail.ID != row.ID {
		t.Fatal("wrong evidence selected", view.Texts())
	}
	clickNavigation(t, view, "返回")
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if app.fleet != nil || app.snippets.script != s || !view.HasText("主机输出") || s.chosen[0].selected {
		t.Fatal("missing original results after close", view.Texts())
	}
}

const twoHostFleetPlan = `{"steps":[{"purpose":"检查磁盘空间","hosts":["H1","H2"],"check":"disk","condition":"always"},{"purpose":"检查 inode","hosts":["H1","H2"],"check":"inode","condition":"root_gte","threshold":90,"after":1}]}`

func TestFleetAliasesAvoidRealIdentitiesAcrossPreviews(t *testing.T) {
	first := store.Host{ID: 1, Name: "H2", Address: "192.0.2.10", Username: "h3"}
	second := store.Host{ID: 2, Name: "h1", Address: "192.0.2.20", GroupID: 7}
	jump := store.Host{ID: 3, Address: "H4"}
	const question = "Compare 192.0.2.10 and h1"
	d := &fleetDialog{
		targets: []fleetTarget{
			{host: first, route: []store.Host{first}},
			{host: second, route: []store.Host{jump, second}, groupNames: map[int64]string{7: "h5"}},
		},
		script: &scriptPanel{}, question: question, include: map[string]bool{"E1": true, "E2": true},
		results: []ai.FleetResult{
			{ID: "E1", Status: "success", Output: "h2 192.0.2.10 H3"},
			{ID: "E2", Status: "success", Output: "H1 192.0.2.20 h4 H5"},
		},
	}
	d.indexAliases()
	d.latest = d.results
	if strings.Join(d.hosts, ",") != "H6,H7" || d.byHost["H6"].ID != first.ID || d.byHost["H7"].ID != second.ID {
		t.Fatal("task alias collides with a real identity", d.hosts)
	}
	preview, err := d.buildMessage(true)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Question string
		Evidence []fleetEvidence
	}
	if err := json.Unmarshal([]byte(preview.body), &got); err != nil || got.Question != "Compare H6 and H7" || len(got.Evidence) != 2 ||
		got.Evidence[0].Host != "H6" || got.Evidence[0].Output != "H6 H6 ⟦REDACTED⟧" ||
		got.Evidence[1].Host != "H7" || got.Evidence[1].Output != "H7 H7 ⟦REDACTED⟧ ⟦REDACTED⟧" {
		t.Fatal("host and evidence aliases diverged", preview.body, err)
	}
	if again, err := d.buildMessage(true); err != nil || again.body != preview.body || d.question != question {
		t.Fatal("repeat preview changed the question or task aliases", err)
	}
}

func TestFleetReviewedFlow(t *testing.T) {
	var calls atomic.Int32
	requests := make(chan string, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body aiTestPayload
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Messages) != 2 {
			t.Error("bad model request")
			return
		}
		requests <- body.Messages[1].Content
		switch calls.Add(1) {
		case 1:
			replyAI(w, twoHostFleetPlan)
		case 2:
			replyAI(w, `{"advice":[{"host":"H1","id":"E1","analysis":"磁盘接近上限","change":"审阅日志保留策略","impact":"涉及归档","verify":"再次核对容量","rollback":"还原原值"},{"host":"H2","id":"E1","analysis":"错误引用"}]}`)
		case 3:
			replyAI(w, `{"steps":[{"purpose":"检查内核版本","hosts":["H1"],"check":"kernel"}]}`)
		default:
			t.Error("automatic retry")
		}
	}))
	defer server.Close()
	var checks atomic.Int32
	app, _, _ := fleetRunFixture(t, 2, func(i int, cmd string) string {
		checks.Add(1)
		switch cmd {
		case sshproxy.DiagnosticCommand("disk"):
			return diskSample([]int{9, 96}[i])
		case sshproxy.DiagnosticCommand("inode"):
			if i != 1 {
				t.Error("branch executed below threshold")
			}
			return "Filesystem Inodes IUsed IFree IUse% Mounted on\n/dev/root 300 210 90 70% /\n"
		}
		t.Error("unexpected command")
		return ""
	})
	enableTestAI(t, app, server.URL)
	if err := app.store.SaveGuardRule(t.Context(), app.vault, store.GuardRule{Name: "Review inode", Pattern: "/bin/df -Pi", Action: "confirm"}); err != nil {
		t.Fatal(err)
	}
	if err := app.loadHosts(); err != nil {
		t.Fatal(err)
	}
	view := ui.NewTester(app.View, 960, 640)
	d := openSelectedFleet(t, app, view)
	if calls.Load() != 0 || checks.Load() != 0 {
		t.Fatal("background request")
	}
	view.Type("检查 worker-1.example token=private")
	send := func(label string, next fleetPage) {
		t.Helper()
		before := calls.Load()
		clickNavigation(t, view, label)
		view.Frame()
		if d.page != fleetMessage || d.message == nil || calls.Load() != before {
			t.Fatal("missing independent review", d.err, view.Texts())
		}
		approved := d.message.body
		if strings.Contains(approved, "worker-") || strings.Contains(approved, "private") || !strings.Contains(approved, "H1") {
			t.Fatal("unmasked message", approved)
		}
		saveWorkspaceFrame(t, view, "fleet-request.png")
		clickNavigation(t, view, "发送")
		waitCond(t, 5*time.Second, func() bool {
			view.Frame()
			return d.err != "" || d.page == next && (d.review == nil || d.review.run != nil)
		}, "reviewed response")
		if d.err != "" || len(requests) != 1 || <-requests != approved {
			t.Fatal("request differed from preview", d.err)
		}
		view.Frame()
	}
	send("生成计划", fleetAuthorization)
	if checks.Load() != 0 || d.review.run == nil || len(d.review.run.items) != 4 {
		t.Fatal("plan executed before authorization")
	}
	saveWorkspaceFrame(t, view, "fleet-plan.png")
	for _, id := range []string{"E1", "E2", "E3"} {
		clickNavigation(t, view, "授权 "+id)
	}
	if _, ready := fleetSelection(d.review.run); ready {
		t.Fatal("guard confirmation was implied")
	}
	clickNavigation(t, view, "守卫单次放行 E3")
	view.Frame()
	approval := d.review
	clickNavigation(t, view, "授权并检查 (3)")
	app.runUI(func() { app.authorizeFleet(d, approval) })
	waitCond(t, 6*time.Second, func() bool { view.Frame(); return d.page == fleetOverview }, "diagnostic results")
	if checks.Load() != 3 || len(d.results) != 4 || d.results[3].Status != "unauthorized" || d.report == "" {
		t.Fatal("wrong authorization or execution", checks.Load(), d.results)
	}
	if d.comparisons[0].Above != 1 {
		t.Fatal("missing local metric")
	}
	send("分析结果", fleetSuggestions)
	if checks.Load() != 3 || len(d.advice) != 2 || !d.advice[0].Linked || d.advice[1].Linked || !strings.Contains(d.report, "待核实") || strings.Contains(d.report, "/dev/root") {
		t.Fatal("wrong attribution or unsafe report", d.report)
	}
	saveWorkspaceFrame(t, view, "fleet-advice.png")
	clickNavigation(t, view, "返回")
	send("调整计划", fleetAuthorization)
	if len(d.review.changes) == 0 || d.review.run.items[0].authorized || checks.Load() != 3 {
		t.Fatal("new plan reused old authorization")
	}
	d.review.run.expires = time.Now().Add(-time.Second)
	d.review.run.items[0].authorized = true
	app.authorizeFleet(d, d.review)
	view.Frame()
	if !view.HasText("重新预览") || d.running != nil {
		t.Fatal("expired approval released")
	}
	clickNavigation(t, view, "重新预览")
	waitCond(t, 4*time.Second, func() bool { view.Frame(); return d.review != nil && d.review.run != nil }, "fresh approval")
	if d.review.run.items[0].authorized || calls.Load() != 3 || checks.Load() != 3 {
		t.Fatal("refresh repeated work")
	}
	clickNavigation(t, view, "返回")
	clickNavigation(t, view, "运维报告")
	view.Frame()
	saveWorkspaceFrame(t, view, "fleet-report.png")
	if !view.HasText("导出 Markdown…") {
		t.Fatal(view.Texts())
	}
	app.runUI(func() { app.LockVault("test") })
	if app.fleet != nil || d.report != "" || len(d.results) > 0 || len(d.targets) > 0 {
		t.Fatal("lock retained diagnostic data")
	}
}

func TestFleetRequestPolicyAndLimits(t *testing.T) {
	var requests atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer model.Close()
	app, targets, _ := fleetRunFixture(t, 2, func(int, string) string { t.Error("unexpected SSH"); return "" })
	if err := app.loadHosts(); err != nil {
		t.Fatal(err)
	}
	ids := []int64{targets[0].host.ID, targets[1].host.ID, targets[0].host.ID}
	settings := enableTestAI(t, app, "https://model.example/v1")
	settings.Hosts[ids[0]] = ai.LocalOnly
	if err := app.store.SaveAISettings(t.Context(), app.vault, settings, nil, false); err != nil {
		t.Fatal(err)
	}
	app.openInventoryFleet(ids)
	d := app.fleet
	if d == nil || d.restricted == "" || len(d.hosts) != 2 {
		t.Fatal("mixed policies not applied")
	}
	d.question = "question"
	app.previewFleetMessage(d, false)
	if d.message != nil {
		t.Fatal("remote analysis enabled")
	}
	app.closeFleet()
	settings = enableTestAI(t, app, model.URL)
	app.openInventoryFleet(ids)
	d = app.fleet
	d.question = strings.Repeat("问", ai.MaxTextBytes/3)
	app.previewFleetMessage(d, false)
	if d.message != nil || d.err == "" {
		t.Fatal("payload overhead not counted")
	}
	d.question = "question"
	app.previewFleetMessage(d, false)
	if d.message == nil {
		t.Fatal(d.err)
	}
	settings.Hosts[ids[1]] = ai.Disabled
	if err := app.store.SaveAISettings(t.Context(), app.vault, settings, nil, false); err != nil {
		t.Fatal(err)
	}
	app.sendFleetMessage(d, d.message)
	if app.fleet != nil || requests.Load() != 0 {
		t.Fatal("stale request after tightening policy")
	}
}

func TestFleetRetryAndLateResults(t *testing.T) {
	var checks atomic.Int32
	app, targets, _ := fleetRunFixture(t, 2, func(int, string) string { checks.Add(1); return "6.8.0\n" })
	original := app.dialConnFn
	var failed atomic.Bool
	app.dialConnFn = func(ctx context.Context, addr string) (net.Conn, error) {
		if strings.HasPrefix(addr, "worker-0.") && !failed.Swap(true) {
			return nil, errors.New("unavailable")
		}
		return original(ctx, addr)
	}
	if err := app.loadHosts(); err != nil {
		t.Fatal(err)
	}
	app.openInventoryFleet([]int64{targets[0].host.ID, targets[1].host.ID})
	view := ui.NewTester(app.View, 960, 640)
	d := app.fleet
	app.reviewFleetPlan(d, fleetRunPlan(d.targets, "kernel"), "")
	run := func(count int) {
		t.Helper()
		waitCond(t, 5*time.Second, func() bool { view.Frame(); return d.review != nil && d.review.run != nil }, "plan")
		if len(d.review.run.items) != count {
			t.Fatal("wrong retry scope")
		}
		for _, item := range d.review.run.items {
			if item.authorized {
				t.Fatal("implicit approval")
			}
			clickNavigation(t, view, "授权 "+item.result.ID)
		}
		clickNavigation(t, view, fmt.Sprintf("授权并检查 (%d)", count))
		waitCond(t, 5*time.Second, func() bool { view.Frame(); return d.page == fleetOverview }, "outcomes")
	}
	run(2)
	if checks.Load() != 1 || !retryableFleetStatus(d.results[1].Status) {
		t.Fatal("expected one failed target", d.results)
	}
	app.lang = LangEn
	view.Frame()
	saveWorkspaceFrame(t, view, "fleet-retry-en.png")
	clickNavigation(t, view, "Retry E2")
	app.lang = LangZhCN
	run(1)
	if checks.Load() != 2 || len(d.results) != 3 || d.results[2].Attempt != 2 || d.results[2].Status != "success" || len(d.latest) != 2 {
		t.Fatal("wrong retry", d.results)
	}
}

func TestFleetStopModelThenLock(t *testing.T) {
	var calls, stops atomic.Int32
	server := pendingModel(&calls, &stops)
	defer server.Close()
	app, targets, _ := fleetRunFixture(t, 1, func(int, string) string { t.Error("unexpected execution"); return "" })
	enableTestAI(t, app, server.URL)
	if err := app.loadHosts(); err != nil {
		t.Fatal(err)
	}
	app.openInventoryFleet([]int64{targets[0].host.ID})
	d := app.fleet
	d.question = "disk"
	for i := int32(1); i <= 2; i++ {
		app.previewFleetMessage(d, false)
		m := d.message
		app.sendFleetMessage(d, m)
		waitCond(t, 4*time.Second, func() bool { return calls.Load() == i }, "model request")
		if i == 1 {
			app.stopFleet(d)
			if d.message != nil || !d.stopped || d.report == "" || d.review != nil {
				t.Fatal("missing stopped report")
			}
		} else {
			app.runUI(func() { app.LockVault("test") })
			if app.fleet != nil || d.ctx != nil || d.report != "" || d.question != "" {
				t.Fatal("lock retained task")
			}
		}
		waitCond(t, 4*time.Second, func() bool { return stops.Load() == i }, "cancelled stream")
		if m.body != "" || m.request != nil || calls.Load() != i {
			t.Fatal("stale or duplicated request")
		}
	}
}

func TestFleetRejectsInvalidModelAndSourceLoss(t *testing.T) {
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			replyAI(w, `{"steps":[{"hosts":["H1"],"check":"disk","purpose":"test","command":"echo extra"}]}`)
			return
		}
		replyAI(w, strings.Repeat("x", ai.MaxTextBytes+1))
	}))
	defer model.Close()
	app, targets, _ := fleetRunFixture(t, 1, func(int, string) string { t.Error("unexpected diagnostic"); return "" })
	enableTestAI(t, app, model.URL)
	if err := app.loadHosts(); err != nil {
		t.Fatal(err)
	}
	host := targets[0].host
	app.openInventoryFleet([]int64{host.ID})
	d := app.fleet
	d.question = "disk"
	for i := int32(1); i <= 2; i++ {
		app.previewFleetMessage(d, false)
		app.sendFleetMessage(d, d.message)
		waitCond(t, 5*time.Second, func() bool { app.pollFleet(d); return d.message == nil }, "model failure")
		if !d.modelError || d.err == "" || d.review != nil || d.report == "" || calls.Load() != i {
			t.Fatal("invalid response admitted", d.err)
		}
	}
	app.previewFleetMessage(d, false)
	host.Address = "changed.invalid"
	if err := testCredentialWriter(t, app).UpdateHost(&host); err != nil {
		t.Fatal(err)
	}
	app.sendFleetMessage(d, d.message)
	if app.fleet != nil || calls.Load() != 2 {
		t.Fatal("old target sent after edit")
	}
}
