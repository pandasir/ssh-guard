package desktopui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"ssh-guard/internal/sshproxy"
)

// Keep one server identity and one vault across two independent App instances.
// SFTP, the exec channel, and the model are test peers. Each new task must
// obtain its own checks, instance attribution, fresh diff and receipts.
func TestMemoryNginxRecurrence(t *testing.T) {
	t.Setenv("SSH_GUARD_TEST_NGINX", "")
	for _, corrected := range []bool{true, false} {
		t.Run(fmt.Sprintf("ports_match_%t", corrected), func(t *testing.T) {
			site := newRemediationSite(t)
			site.orders(t, 8002)
			first, previous := site.fixture(t)
			oldID := previous.agent.id
			oldSession := previous.agent.sources.live[0].sessionID
			view := ui.NewTester(first.View, 1400, 1200)
			click := func(name string) { t.Helper(); view.Frame(); clickNavigation(t, view, name); view.Frame() }
			menu := func(name string) {
				t.Helper()
				click("记忆与流程")
				if err := view.ChooseMenuItem(name); err != nil {
					t.Fatal(err, view.Menu())
				}
				view.Frame()
			}
			menu("记住…")
			if first.hostMemory == nil || !view.HasText("保存任务记录") {
				t.Fatal("no task draft", view.Texts())
			}
			click("启用主机记忆")
			saveWorkspaceFrame(t, view, "remember-selection.png")
			first.hostMemory.edit.task.Project = "orders"
			click("保存所选")
			if first.hostMemory != nil {
				t.Fatal(first.hostMemory.err)
			}
			menu("主机记忆…")
			click("历史任务")
			click("HTTP 502")
			click("保存为流程")
			saveWorkspaceFrame(t, view, "runbook-editor.png")
			first.hostMemory.edit.book.Name = "orders 502"
			first.hostMemory.edit.book.Verification = "check three requests"
			click("保存")
			if len(first.hostMemory.file.data.Runbooks) != 1 {
				t.Fatal("could not save runbook", first.hostMemory.err)
			}
			data, err := json.Marshal(first.hostMemory.file.data)
			if err != nil || strings.Contains(string(data), site.root) || strings.Contains(string(data), oldID) || strings.Contains(string(data), oldSession) {
				t.Fatal("unexpected task fields persisted")
			}
			first.Shutdown()
			if first.hostMemory != nil || previous.agent != nil {
				t.Fatal("task or memory dialog survived exit")
			}
			config, err := os.ReadFile(site.config)
			if err != nil {
				t.Fatal(err)
			}
			if corrected {
				updated := strings.Replace(string(config), "127.0.0.1:8002", "127.0.0.1:8102", 1)
				if err := os.WriteFile(site.config, []byte(updated), 0600); err != nil {
					t.Fatal(err)
				}
				now := time.Now().UTC()
				log := now.Add(-11*time.Minute).Format(time.RFC3339) + " status=200 route=/api/orders\n" + now.Add(-time.Minute).Format(time.RFC3339) + " status=502 route=/api/orders upstream=127.0.0.1:8102 service=api-b\n"
				if err := os.WriteFile(site.log, []byte(log), 0600); err != nil {
					t.Fatal(err)
				}
			}
			a, err := NewApp(Options{DataDir: first.dataDir, DialConn: first.dialConnFn, SkipLoadVT: true})
			if err != nil {
				t.Fatal(err)
			}
			defer a.Shutdown()
			a.unlockPass = "test-master-password"
			a.submitUnlock()
			if !a.unlocked {
				t.Fatal(a.unlockErr)
			}
			requests := make(chan aiTestPayload, 3)
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var payload aiTestPayload
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Error(err)
					return
				}
				requests <- payload
				replyAI(w, "核对本次日志、配置与监听端口。[E1] [E2] [E3]")
			}))
			defer model.Close()
			enableTestAI(t, a, model.URL)
			a.runUI(func() { a.connectHost(previous.host.ID) })
			waitForDrawer(t, a, "new session", func() bool { return a.activeSessionTab() != nil && a.activeSessionTab().status == "connected" })
			p := a.activeSessionTab()
			a.runUI(func() { a.openAIChat(true) })
			view = ui.NewTester(a.View, 1400, 1200)
			d := a.aiChat
			d.question = "上次那个问题又出现了"
			click("预览")
			saveWorkspaceFrame(t, view, "memory-review.png")
			if len(requests) != 0 || !strings.Contains(d.preview, "HTTP 502") || !strings.Contains(d.preview, "orders") || !strings.Contains(d.preview, "systemd") || p.agent != nil {
				t.Fatal("lost context after exit", d.preview, d.err)
			}
			click("返回修改")
			menu("主机记忆…")
			click("运维流程")
			click("orders 502")
			click("Agent")
			if a.hostMemory != nil || d.review == nil || d.review.auto || d.review.plan.scope != (sshproxy.AgentScope{}) || d.review.plan.runbookReady() == nil || p.repair != nil {
				t.Fatal("old grant, operation or path reused", d.err, view.Texts())
			}
			d.review.plan.scope = sshproxy.AgentScope{Service: "api-b", LogPath: site.log, ConfigPath: site.config}
			d.review.refreshChecks()
			view.Frame()
			saveWorkspaceFrame(t, view, "runbook-checks.png")
			click("授权检查")
			if p.agent == nil {
				t.Fatal("runbook did not start", d.err)
			}
			task := p.agent
			s := waitAgentState(t, task, agentReviewSend)
			if task.id == oldID || task.sources.live[0].sessionID == oldSession || len(requests) != 0 || len(s.steps) != 3 || len(s.input.Results) != 3 || s.rounds != 0 {
				t.Fatal("checks did not stay local", s.phase, s.notice)
			}
			if !task.accept(s.seq, s.input.Prompt) {
				t.Fatal("cannot approve current evidence")
			}
			s = waitAgentState(t, task, agentFinished)
			if len(requests) != 1 || !s.verified || s.rounds != 1 {
				t.Fatal("missing current evidence", s.answer, s.notice)
			}
			sent := <-requests
			if len(sent.Messages) != 8 || strings.Contains(sent.Messages[1].Content, site.root) {
				t.Fatal("unexpected results payload", sent)
			}
			view.Frame()
			if corrected {
				match := currentPortMatch(s.steps, false)
				if !strings.Contains(match, "8102") || !view.HasText(match) || agentPortMismatch(s.steps, false) != "" {
					t.Fatal("did not rule out old hypothesis", match, view.Texts())
				}
				a.openRemediation(p)
				if p.repair != nil || site.loads.Load() != 0 {
					t.Fatal("corrected service reached repair")
				}
				t.Log(match)
				return
			}
			click("Agent")
			r := p.repair
			if r == nil || r.phase != repairIntent || r.form.port != "" || r.form.backupDir != "" || r.plan != nil || !strings.HasPrefix(r.id, task.id+".") {
				t.Fatal("previous port or backup reused")
			}
			click("预期端口 8102")
			r.form.backupDir, r.form.route = site.backup, "/api/orders"
			r.form.window = "3"
			a.prepareRemediation(p)
			waitForDrawer(t, a, "fresh diff", func() bool { return r.phase == repairReview || r.err != "" })
			a.runUI(func() {
				if r.err != "" || r.diff == nil || slices.Contains(r.approved, true) || string(r.plan.original) != string(config) || !strings.Contains(string(r.plan.content), "127.0.0.1:8102") {
					t.Fatalf("invalid current proposal %q", r.err)
				}
				for i := range r.approved {
					r.approved[i] = true
				}
				a.approveRemediation(p)
			})
			waitForDrawer(t, a, "current verification", func() bool { return r.current == "verify" || r.err != "" })
			site.orders(t, 8102)
			waitForDrawer(t, a, "verified", func() bool { return r.phase == repairResult || r.err != "" })
			a.runUI(func() {
				if len(r.results) != 5 || r.err != "" || site.loads.Load() != 1 {
					t.Fatal("new repair was not completed", r.err, r.results)
				}
				last := r.results[4]
				if last.status != "success" || last.traffic.Requests != 3 || last.record.SessionID != task.sources.live[0].sessionID || last.record.TaskID != r.id {
					t.Fatal("unattributed verification", last)
				}
				draft := a.memoryCandidate(p, false)
				if draft == nil || draft.task.Verification != "success" || len(draft.task.Checks) != 3 || len(draft.task.Actions) != 5 {
					t.Fatal("repair omitted from candidate")
				}
				raw, _ := json.Marshal(draft.task)
				if strings.Contains(string(raw), site.root) || strings.Contains(string(raw), last.record.OperationID) {
					t.Fatal("backup or receipt leaked")
				}
				t.Logf("verified %d requests on port %d, reloads %d", last.traffic.Requests, last.record.Port, site.loads.Load())
			})
		})
	}
}
