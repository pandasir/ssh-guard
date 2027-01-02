package desktopui

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"ssh-guard/internal/sshproxy"
)

func agentTestModel(t *testing.T, actions ...string) *httptest.Server {
	t.Helper()
	var count atomic.Int32
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request aiTestPayload
		index := int(count.Add(1)) - 1
		if index >= len(actions) || r.URL.Path != "/chat/completions" || json.NewDecoder(r.Body).Decode(&request) != nil || !request.Stream {
			t.Errorf("unexpected request %d", index)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if index == len(actions)-1 {
			replyAI(w, actions[index])
			return
		}
		agentRespond(w, actions[index], index)
	}))
}

func agentRespond(w http.ResponseWriter, name string, id int) {
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"step%d","type":"function","function":{"name":%q,"arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`+"\n\ndata: [DONE]\n\n", id, name)
}

func beginAgentTest(t *testing.T, a *App, p *SessionTab, scope sshproxy.AgentScope, auto bool) *agentTask {
	t.Helper()
	var task *agentTask
	a.runUI(func() {
		a.openAgent()
		d := a.aiChat
		if d == nil {
			t.Fatal("no task composer")
		}
		d.question = "why is this slow?"
		a.newAgentReview(d)
		if d.review == nil {
			t.Fatalf("missing review: %s", d.err)
		}
		d.review.plan.scope = scope
		d.review.refreshChecks()
		d.review.auto = auto
		a.approveAgent(d)
		task = p.agent
		if task == nil {
			t.Fatalf("could not start: %s", d.err)
		}
	})
	return task
}

func waitAgentState(t *testing.T, task *agentTask, phase agentPhase) agentSnapshot {
	t.Helper()
	deadline := time.After(12 * time.Second)
	for {
		s := task.snapshot()
		if s.phase == phase {
			return s
		}
		if s.phase >= agentFinished {
			t.Fatalf("unexpected terminal state %d: %s (%v)", s.phase, s.notice, s.steps)
		}
		select {
		case <-deadline:
			t.Fatalf("waiting for %d, current %d: %s (%v)", phase, s.phase, s.notice, s.steps)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func agentLoadFixture(t *testing.T) *testSSHServer {
	server := newTestSSHServer(t, "fixture")
	var count atomic.Int32
	server.execOutput = func(cmd string) string {
		if !strings.Contains(cmd, "/proc/stat") {
			t.Errorf("unexpected check %q", cmd)
			return ""
		}
		n := count.Add(1)
		return fmt.Sprintf("cpu %d 0 0 %d 0 0 0 0\nMemTotal: 8000 kB\nMemAvailable: 5000 kB\nuptime 1000.2 42\nload 0.5 1.0 0.3\n@network\n@mounts\n/dev/root 1000 300 700 30%% /\n@processes\n  25 95.3 256 app-worker\n", n*98, n*2)
	}
	return server
}

func TestAgentSlowServerInBackground(t *testing.T) {
	app, pane := connectedFixture(t, agentLoadFixture(t))
	model := agentTestModel(t, "resources", "processes", "Sustained CPU pressure [E1], the same process ranks first [E2].")
	defer model.Close()
	enableTestAI(t, app, model.URL)
	task := beginAgentTest(t, app, pane, sshproxy.AgentScope{}, true)
	app.runUI(app.dismissAIChat)
	s := waitAgentState(t, task, agentFinished)
	if s.rounds != 3 || !s.verified || len(s.steps) != 2 || s.steps[0].facts["cpu_percent"] != 98 || s.steps[1].facts["top_repeated"] != 1 || len(s.sent) != 3 || strings.Contains(s.sent[2], "app-worker") {
		t.Fatal("invalid observations", s.steps, s.sent, s.notice)
	}
	if app.aiChat != nil {
		t.Fatal("background diagnostic stole focus")
	}
}

const agentTestDisk = "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/root 1000 600 400 60% /\nFilesystem Inodes IUsed IFree IUse% Mounted on\n/dev/root 1000 1000 0 100% /\n"

func TestAgentExplicitSendAndRevoke(t *testing.T) {
	srv := newTestSSHServer(t, "fixture")
	srv.execOutput = func(string) string { return agentTestDisk }
	app, pane := connectedFixture(t, srv)
	payloads := make(chan string, 4)
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		payloads <- string(raw)
		if calls.Add(1) == 1 {
			agentRespond(w, "filesystem", 1)
		} else {
			replyAI(w, "No inodes left [E1]")
		}
	}))
	defer model.Close()
	enableTestAI(t, app, model.URL)
	app.openAgent()
	d := app.aiChat
	d.question = "Disk usage?"
	d.attachments.items = []aiAttachment{{label: "Log", text: "One-time evidence 192.0.2.1"}}
	app.newAgentReview(d)
	if d.review == nil || d.review.auto || calls.Load() != 0 {
		t.Fatalf("unexpected preview: %v", d.err)
	}
	first := d.preview
	app.approveAgent(d)
	task := pane.agent
	if task == nil {
		t.Fatal(d.err)
	}
	s := waitAgentState(t, task, agentReviewSend)
	if calls.Load() != 1 || strings.Contains(first, "192.0.2.1") || !strings.Contains(first, "One-time evidence") || len(s.input.Results) != 1 {
		t.Fatal(first, s)
	}
	var req aiTestPayload
	if json.Unmarshal([]byte(<-payloads), &req) != nil || req.Messages[1].Content != first {
		t.Fatal("did not send reviewed first turn")
	}
	if task.accept(s.seq, strings.Repeat("x", 64<<10)) || calls.Load() != 1 {
		t.Fatal("oversize dynamic input was submitted")
	}
	if !task.accept(s.seq, s.input.Prompt) || task.accept(s.seq, s.input.Prompt) {
		t.Fatal("review consumed incorrectly")
	}
	final := waitAgentState(t, task, agentFinished)
	raw := <-payloads
	if strings.Contains(raw, "One-time evidence") || json.Unmarshal([]byte(raw), &req) != nil || req.Messages[1].Content != s.input.Prompt || req.Messages[3].Content != s.input.Results[0].Content || final.sent[1] != agentPreview(s.input) {
		t.Fatal("sent an unapproved result", raw)
	}
}

func TestAgentWorkspaceReview(t *testing.T) {
	app, pane := connectedFixture(t, newTestSSHServer(t, "fixture"))
	model := agentTestModel(t, "?Which instance?")
	defer model.Close()
	enableTestAI(t, app, model.URL)
	view := ui.NewTester(app.View, 960, 640)
	view.Frame()
	clickNavigation(t, view, "AI 排查")
	view.Frame()
	if app.aiChat == nil || !app.aiChat.diagnose || !view.Focused("输入问题") {
		t.Fatal(view.Texts())
	}
	view.Type("为什么会出现 502？")
	clickNavigation(t, view, "核对排查范围")
	view.Frame()
	if !view.HasText("授权并发送") || app.aiChat.review == nil || pane.agent != nil {
		t.Fatal(view.Texts())
	}
	saveWorkspaceFrame(t, view, "diagnose-review.png")
	clickNavigation(t, view, "授权并发送")
	if pane.agent == nil {
		t.Fatal(view.Texts(), app.aiChat.err)
	}
	waitAgentState(t, pane.agent, agentClarify)
	view.Frame()
	if !view.HasText("Which instance?") {
		t.Fatal(view.Texts())
	}
	clickNavigation(t, view, "停止任务")
	view.Frame()
	clickNavigation(t, view, "关闭任务")
	view.Frame()
	if pane.agent != nil {
		t.Fatal("task did not close")
	}
	view.SetSize(1280, 820)
	app.runUI(func() { app.lang = LangEn })
	view.Frame()
	clickNavigation(t, view, "Ask")
	view.Frame()
	if app.aiChat.diagnose || !view.HasText("AI Chat") {
		t.Fatal(view.Texts())
	}
	clickNavigation(t, view, "Diagnose")
	view.Frame()
	if !app.aiChat.diagnose || !view.HasText("Review checks") {
		t.Fatal(view.Texts())
	}
}
