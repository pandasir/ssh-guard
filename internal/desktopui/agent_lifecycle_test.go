package desktopui

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func agentDiskFixture(t *testing.T) (*App, *SessionTab, *atomic.Int32) {
	t.Helper()
	calls := new(atomic.Int32)
	server := newTestSSHServer(t, "fixture")
	server.execOutput = func(cmd string) string {
		calls.Add(1)
		if cmd == "LC_ALL=C /bin/df -aPk" {
			return "unavailable"
		}
		if !strings.Contains(cmd, "df -Pi") {
			t.Errorf("unexpected command %q", cmd)
		}
		return agentTestDisk
	}
	a, p := connectedFixture(t, server)
	return a, p, calls
}

func TestAgentAuthorizationBinding(t *testing.T) {
	a, p, calls := agentDiskFixture(t)
	server := agentTestModel(t, "filesystem", "OK [E1]")
	defer server.Close()
	cfg := enableTestAI(t, a, server.URL)
	target, err := a.bindAgent(p, cfg)
	if err != nil {
		t.Fatal(err)
	}
	p.ephemeral = true
	if a.canDiagnose(p) {
		t.Fatal("ephemeral connection allowed")
	}
	p.ephemeral = false
	previous := p.host.RouteMode
	p.host.RouteMode = store.RoutePTYJump
	if a.canDiagnose(p) {
		t.Fatal("PTY jump allowed")
	}
	p.host.RouteMode = previous
	a.runUI(func() { a.splitTerminalPane(p, p.host.ID, false) })
	waitForDrawer(t, a, "second pane", func() bool { return a.activeSessionTab() != p && a.activeSessionTab().status == "connected" })
	second := a.activeSessionTab()
	a.runUI(func() {
		a.openAgent()
		d := a.aiChat
		d.question = "disk"
		a.newAgentReview(d)
		if d.review == nil {
			t.Fatal(d.err)
		}
		if a.startAgent(d, target, d.review.plan) == nil || second.agent != nil {
			t.Fatal("scope reused by a different connection")
		}
		plan := d.review.plan
		plan.scope.Path = "/different"
		if a.startAgent(d, d.review.source, plan) == nil {
			t.Fatal("approved path changed")
		}
		a.dismissAIChat()
		a.focusTerminalPane(p)
	})
	task := beginAgentTest(t, a, p, sshproxy.AgentScope{Path: "/"}, false)
	waiting := waitAgentState(t, task, agentReviewSend)
	a.runUI(func() { a.focusTerminalPane(second) })
	if second.agent != nil || task.snapshot().phase != agentReviewSend || a.aiChat == nil || a.aiChat.pane != second || a.aiChat.diagnose {
		t.Fatal("task left original pane")
	}
	a.runUI(func() { a.focusTerminalPane(p); a.reconnectTab(p) })
	if p.agent != nil || task.accept(waiting.seq, waiting.input.Prompt) || calls.Load() != 1 || task.snapshot().phase != agentInvalid {
		t.Fatal("approval survived reconnect")
	}
}

func TestAgentModelAndConnectionInvalidation(t *testing.T) {
	for _, change := range []string{"lock", "endpoint", "group"} {
		t.Run(change, func(t *testing.T) {
			a, p, calls := agentDiskFixture(t)
			var starts, stops atomic.Int32
			server := pendingModel(&starts, &stops)
			defer server.Close()
			settings := enableTestAI(t, a, server.URL)
			task := beginAgentTest(t, a, p, sshproxy.AgentScope{}, true)
			waitCond(t, 3*time.Second, func() bool { return starts.Load() == 1 }, "streaming reply")
			switch change {
			case "lock":
				a.runUI(func() { a.LockVault("") })
			case "endpoint":
				settings.Model = "other-model"
				if err := a.store.SaveAISettings(t.Context(), a.vault, settings, nil, false); err != nil {
					t.Fatal(err)
				}
			case "group":
				if err := a.store.SaveHostLabel(store.GroupLabel, 0, "other"); err != nil {
					t.Fatal(err)
				}
				groups, err := a.store.ListHostLabels(store.GroupLabel)
				if err != nil {
					t.Fatal(err)
				}
				host, err := a.store.GetHost(p.host.ID)
				if err != nil {
					t.Fatal(err)
				}
				host.GroupID = groups[0].ID
				if err := testCredentialWriter(t, a).UpdateHost(host); err != nil {
					t.Fatal(err)
				}
			}
			waitCond(t, 4*time.Second, func() bool { return chanReady(task.done) && stops.Load() == 1 }, "cancelled request")
			s := task.snapshot()
			if s.phase != agentInvalid || len(s.sent) != 0 || s.answer != "" || calls.Load() != 0 || starts.Load() != 1 {
				t.Fatal("invalidation retained live data", s.phase)
			}
		})
	}
}

func TestAgentAutoSendRevocation(t *testing.T) {
	a, p, calls := agentDiskFixture(t)
	var n atomic.Int32
	cancelled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		switch n.Add(1) {
		case 1:
			agentRespond(w, "filesystem", 1)
		case 2:
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"fragment"}}]}`+"\n\n")
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				close(cancelled)
			case <-time.After(5 * time.Second):
			}
		default:
			t.Error("unexpected followup")
		}
	}))
	defer server.Close()
	enableTestAI(t, a, server.URL)
	task := beginAgentTest(t, a, p, sshproxy.AgentScope{Path: "/"}, true)
	waitCond(t, 3*time.Second, func() bool { return n.Load() == 2 }, "automatic stream")
	if !task.snapshot().autoSending || task.snapshot().answer != "" {
		t.Fatal("partial data disclosed")
	}
	task.revoke()
	waitCond(t, 2*time.Second, func() bool { return chanReady(cancelled) }, "automatic cancellation")
	s := task.snapshot()
	if s.phase != agentReviewSend || s.answer != "" || s.plan.autoLimit != 0 || s.automatic != 1 || calls.Load() != 1 || n.Load() != 2 {
		t.Fatal(s)
	}
	task.remove(s.seq, 0)
	next := task.snapshot()
	if next.phase != agentPaused || !next.steps[0].removed || len(next.input.Results) > 0 || task.accept(s.seq, s.input.Prompt) {
		t.Fatal("stale approval retained")
	}
	task.stop(false)
	task.stop(false)
	if n.Load() != 2 || task.snapshot().phase != agentFinished {
		t.Fatal("stop dispatched new request")
	}
}

func TestAgentModelFailureAndNoProgress(t *testing.T) {
	for _, tt := range []struct {
		name, action string
		checks       int32
	}{
		{"same tool", "filesystem", 1},
		{"outside scope", "service", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a, p, calls := agentDiskFixture(t)
			server := agentTestModel(t, tt.action, tt.action, "unexpected")
			defer server.Close()
			enableTestAI(t, a, server.URL)
			task := beginAgentTest(t, a, p, sshproxy.AgentScope{Path: "/"}, true)
			s := waitAgentState(t, task, agentFinished)
			if s.notice == "" || calls.Load() != tt.checks || len(s.steps) != int(tt.checks) || s.answer != "" {
				t.Fatal(s)
			}
		})
	}
}

func TestAgentGuardRequiresOwnApproval(t *testing.T) {
	for _, allow := range []bool{false, true} {
		a, p, calls := agentDiskFixture(t)
		if err := a.store.SaveGuardRule(t.Context(), a.vault, store.GuardRule{Name: "check access", Pattern: "/bin/df", Action: "confirm"}); err != nil {
			t.Fatal(err)
		}
		server := agentTestModel(t, "filesystem", "Check [E1]")
		defer server.Close()
		enableTestAI(t, a, server.URL)
		task := beginAgentTest(t, a, p, sshproxy.AgentScope{Path: "/"}, true)
		s := waitAgentState(t, task, agentGuard)
		if calls.Load() != 0 || s.guard == "" {
			t.Fatal("executed without guard")
		}
		view := ui.NewTester(a.View, 1280, 820)
		view.Frame()
		if !allow {
			clickNavigation(t, view, "拒绝")
			if task.accept(s.seq, "") || calls.Load() != 0 {
				t.Fatal("rejected approval reused")
			}
			waitCond(t, 3*time.Second, func() bool {
				logs, err := a.store.ListAuditLogs(40)
				return err == nil && slices.ContainsFunc(logs, func(l store.AuditLog) bool {
					return l.EventType == "AI_DIAGNOSTIC" && l.BatchID == task.id && l.Reason == "not_executed" && l.Result == "unauthorized"
				})
			}, "denied check audit")
		} else {
			clickNavigation(t, view, "仅放行本次")
			if task.accept(s.seq, "") {
				t.Fatal("duplicate guard confirmation")
			}
			if result := waitAgentState(t, task, agentFinished); !result.verified || calls.Load() != 1 {
				t.Fatal(result)
			}
		}
	}
}

func TestAgentDeadlineAndBudgets(t *testing.T) {
	now := time.Now()
	for _, s := range []agentSnapshot{
		{phase: agentThinking, rounds: agentMaxRounds},
		{phase: agentChecking, used: agentMaxEvidence},
		{phase: agentChecking, checks: 1, plan: agentPlan{limit: 1}},
	} {
		ctx, cancel := context.WithCancel(t.Context())
		task := &agentTask{ctx: ctx, cancel: cancel, now: func() time.Time { return now }, state: s}
		task.state.plan.expires = now.Add(time.Minute)
		if s.plan.limit == 0 {
			task.state.plan.limit = 8
		}
		task.advance()
		if task.snapshot().phase != agentFinished || ctx.Err() == nil {
			t.Fatal("budget ignored")
		}
		cancel()
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	task := &agentTask{ctx: ctx, cancel: cancel, now: func() time.Time { return now }, state: agentSnapshot{phase: agentReviewSend, seq: 2, plan: agentPlan{expires: now.Add(time.Second)}}}
	now = now.Add(time.Minute)
	if task.accept(2, "old") {
		t.Fatal("expired approval")
	}
	p := agentPlan{goal: "Check", limit: 2, autoLimit: 1, expires: now.Add(time.Minute)}
	checks, err := sshproxy.AgentChecks(p.scope)
	if err != nil {
		t.Fatal(err)
	}
	p.tools = []agentPermission{{AgentCheck: checks[0], allowed: true, share: true}, {AgentCheck: checks[1], allowed: true}}
	e := agentEvidence{name: "resources", id: "E1", status: "success", facts: map[string]int64{"cpu_percent": 101}}
	if _, _, err := p.nextInput([]agentEvidence{e}, false); err == nil {
		t.Fatal("out of domain")
	}
	e.facts = map[string]int64{"unreviewed": 1}
	if _, _, err := p.nextInput([]agentEvidence{e}, false); err == nil {
		t.Fatal("unknown data")
	}
	e.facts = map[string]int64{"cpu_percent": 90}
	p.tools[0].excluded = map[string]bool{"cpu_percent": true}
	approved := p.clone()
	delete(p.tools[0].excluded, "cpu_percent")
	if input, auto, err := approved.nextInput([]agentEvidence{e}, false); err != nil || !auto || strings.Contains(agentPreview(input), "cpu_percent") || e.facts["cpu_percent"] != 90 {
		t.Fatal("field exclusion lost or mutated evidence")
	}
	another := agentEvidence{name: "processes", id: "E2", status: "success", facts: map[string]int64{"samples": 2}}
	if _, auto, err := p.nextInput([]agentEvidence{e, another}, false); err != nil || auto {
		t.Fatal("approval widened")
	}
	p.goal = strings.Repeat("a", ai.MaxTextBytes)
	if _, _, err := p.nextInput([]agentEvidence{e}, false); err == nil {
		t.Fatal("limit ignored")
	}
}

func TestAgentPauseAndRecheck(t *testing.T) {
	a, p, calls := agentDiskFixture(t)
	model := agentTestModel(t, "filesystem", "filesystem", "new evidence [E2]")
	defer model.Close()
	enableTestAI(t, a, model.URL)
	task := beginAgentTest(t, a, p, sshproxy.AgentScope{Path: "/", ConfigPath: "/etc/nginx/nginx.conf"}, false)
	previous := waitAgentState(t, task, agentReviewSend)
	a.runUI(func() { a.agentFileChanged(p, "/etc/nginx/nginx.conf") })
	s := task.snapshot()
	if s.phase != agentPaused || !s.steps[0].stale || task.accept(previous.seq, "old") {
		t.Fatal("old approval retained")
	}
	changed := s.plan
	changed.tools = slices.Clone(changed.tools)
	changed.autoLimit = 1
	if !task.resume(s.seq, changed, changed.goal) || task.resume(s.seq, changed, changed.goal) {
		t.Fatal("wrong resumption")
	}
	s = waitAgentState(t, task, agentFinished)
	if !s.verified || s.automatic != 1 || calls.Load() != 2 || s.checks != 2 || len(s.steps) != 2 || !s.steps[0].stale || strings.Contains(s.sent[2], "E1") || agentCitationsValid("previous [E1]", s.steps) {
		t.Fatal(s)
	}
}

func TestAgentReviewNewScope(t *testing.T) {
	a, p, calls := agentDiskFixture(t)
	model := agentTestModel(t, "filesystem", "request_scope", "Compare with current evidence [E1]")
	defer model.Close()
	enableTestAI(t, a, model.URL)
	task := beginAgentTest(t, a, p, sshproxy.AgentScope{Path: "/"}, true)
	s := waitAgentState(t, task, agentClarify)
	if len(s.steps) != 1 || calls.Load() != 1 {
		t.Fatal(s)
	}
	a.runUI(func() {
		d := a.aiChat
		a.reviewAgentAgain(d, task, s)
		d.review.plan.scope.Service = "api-b"
		d.review.refreshChecks()
		if d.review.auto {
			t.Fatal("automatic permission carried over")
		}
		d.preview = "Check with api-b"
		a.approveAgent(d)
	})
	s = waitAgentState(t, task, agentFinished)
	if !s.verified || s.steps[0].stale || calls.Load() != 1 || !strings.Contains(s.sent[2], "inode_free") {
		t.Fatal("failed to retain relevant evidence", s.sent)
	}
}

func TestAgentAutomaticSendQuota(t *testing.T) {
	a, p, calls := agentDiskFixture(t)
	var requests atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		payload := string(raw)
		switch requests.Add(1) {
		case 1:
			if !strings.Contains(payload, "single-use excerpt") {
				t.Error("missing reviewed evidence")
			}
			agentRespond(w, "filesystem", 1)
		case 2:
			if strings.Contains(payload, "single-use excerpt") || strings.Contains(payload, "inode_free") || !strings.Contains(payload, "disk_percent") {
				t.Error("incorrect automatic field set")
			}
			agentRespond(w, "directory", 2)
		default:
			t.Error("unexpected request after exhausting the quota")
		}
	}))
	defer model.Close()
	enableTestAI(t, a, model.URL)
	a.runUI(func() {
		a.openAgent()
		d := a.aiChat
		d.question = "disk space"
		d.attachments.items = []aiAttachment{{label: "log", text: "single-use excerpt"}}
		a.newAgentReview(d)
		d.review.auto = true
		d.review.plan.autoLimit = 1
		for i := range d.review.plan.tools {
			if d.review.plan.tools[i].Name == "filesystem" {
				d.review.plan.tools[i].excluded = map[string]bool{"inode_free": true}
			}
		}
		a.approveAgent(d)
	})
	task := p.agent
	s := waitAgentState(t, task, agentReviewSend)
	if calls.Load() != 2 || s.rounds != 2 || s.automatic != 1 || !strings.Contains(s.sent[0], "single-use excerpt") || strings.Contains(s.sent[1], "single-use excerpt") || strings.Contains(s.sent[1], "inode_free") || !strings.Contains(s.sent[1], "disk_percent") {
		t.Fatal(s.sent)
	}
	task.stop(false)
	if task.accept(s.seq, s.input.Prompt) || task.snapshot().rounds != 2 || requests.Load() != 2 {
		t.Fatal("sent after stop")
	}
}
