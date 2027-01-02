package desktopui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"ssh-guard/internal/ai"
	"ssh-guard/internal/sshproxy"
)

func TestAgentInlineHandoff(t *testing.T) {
	app, pane := connectedFixture(t, newTestSSHServer(t, "fixture"))
	var requests atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		replyAI(w, "Check inodes\n\x60\x60\x60sh\ndf -i .\n\x60\x60\x60")
	}))
	defer model.Close()
	enableTestAI(t, app, model.URL)
	app.platform = "darwin/arm64"
	view := ui.NewTester(app.View, 1280, 820)
	view.Frame()
	view.Key(ui.Super, ui.KeyI)
	view.Type("check space")
	clickNavigation(t, view, "展开对话")
	view.Frame()
	if app.aiTerminal != nil || app.aiChat == nil || app.aiChat.question != "check space" || requests.Load() != 0 {
		t.Fatal("draft lost or sent", view.Texts())
	}
	clickNavigation(t, view, "收起 AI 对话")
	app.runUI(func() { app.openTerminalAI(ai.Generate, "") })
	view.Frame()
	view.Type("check filesystem")
	clickNavigation(t, view, "预览")
	clickNavigation(t, view, "发送")
	waitCond(t, 4*time.Second, func() bool { view.Frame(); return app.aiTerminal.candidate != "" }, "command suggestion")
	clickNavigation(t, view, "排查")
	view.Frame()
	if app.aiTerminal != nil || app.aiChat == nil || !app.aiChat.diagnose || !app.aiChat.useTurn[0] || len(pane.conversation.turns) != 1 || requests.Load() != 1 || pane.conversation.turns[0].command != "df -i ." {
		t.Fatal("lost selected turn", view.Texts())
	}
	clickNavigation(t, view, "输入问题")
	view.Type("check it")
	clickNavigation(t, view, "核对排查范围")
	if !strings.Contains(app.aiChat.preview, "df -i .") || requests.Load() != 1 {
		t.Fatal("command not in review")
	}
	clickNavigation(t, view, "返回")
	view.Frame()
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if app.aiChat != nil || pane.agent != nil || !view.Focused("Terminal") {
		t.Fatal("review stuck or executed on escape", view.Texts())
	}
}

func TestAgentSFTPSelection(t *testing.T) {
	const prefix = "# do not share\n"
	const selected = "proxy_read_timeout 45s;\n"
	app, p, view := openAIEditorFixture(t, "http://127.0.0.1:11434/v1", prefix+selected+"# private\n")
	editor := p.remoteFiles.editor
	editor.view.Select(len(prefix), len(prefix)+len(selected))
	view.Frame()
	clickNavigation(t, view, "AI 审阅")
	view.Frame()
	clickNavigation(t, view, "引用到排查")
	view.Frame()
	d := app.aiChat
	if d == nil || !d.diagnose || d.excerptPath != editor.path || len(d.attachments.items) != 1 {
		t.Fatal("selection not available", view.Texts())
	}
	d.question = "check timeout"
	app.newAgentReview(d)
	if !strings.Contains(d.preview, selected) || strings.Contains(d.preview, "private") || strings.Contains(d.preview, "do not share") || strings.Contains(d.preview, editor.path) || p.agent != nil {
		t.Fatal("wrong selected material", d.preview, d.err)
	}
}

func TestAgentWorkspaceModesAndFallback(t *testing.T) {
	app, pane, calls := agentDiskFixture(t)
	var requests atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Error(w, "no tools", http.StatusBadRequest)
	}))
	defer model.Close()
	enableTestAI(t, app, model.URL)
	view := ui.NewTester(app.View, 960, 640)
	for _, tc := range []struct {
		platform string
		lang     string
		title    string
		mods     ui.Modifiers
		width    int
	}{
		{"darwin/arm64", LangZhCN, "AI 排查", ui.Super, 960}, {"windows", LangEn, "AI Diagnosis", ui.Ctrl | ui.Alt, 1280}, {"linux", LangEn, "AI Diagnosis", ui.Ctrl | ui.Alt, 960},
	} {
		app.platform, app.lang = tc.platform, tc.lang
		view.SetSize(tc.width, 640)
		view.Frame()
		it := app.buildAppMenu(app.platform).ItemByID(menuIDAgent)
		if it == nil || it.Label != tc.title {
			t.Fatal(tc.platform, "missing menu item")
		}
		it.Click(nil, nil)
		view.Frame()
		if app.aiChat == nil || !app.aiChat.diagnose || pane.agent != nil {
			t.Fatal("invalid menu action", view.Texts())
		}
		view.Key(0, ui.KeyEscape)
		view.Frame()
		if app.aiChat != nil || !view.Focused("Terminal") {
			t.Fatal("did not return focus")
		}
		view.Key(tc.mods, ui.KeyI)
		view.Frame()
		if app.aiTerminal == nil {
			t.Fatal(tc.platform, "inline shortcut unavailable")
		}
		view.Key(0, ui.KeyEscape)
		view.Frame()
	}
	clickNavigation(t, view, "Command Palette")
	view.Frame()
	view.Type("AI Diagnosis")
	view.Key(0, ui.KeyEnter)
	view.Frame()
	if app.aiChat == nil || !app.aiChat.diagnose || !view.Focused("Ask a question") {
		t.Fatal(view.Texts())
	}
	view.Type("disk space")
	clickNavigation(t, view, "Review checks")
	view.Frame()
	clickNavigation(t, view, "Approve and send")
	s := waitAgentState(t, pane.agent, agentFinished)
	if s.answer != "" || calls.Load() != 0 || requests.Load() != 1 {
		t.Fatal("text-only failure was retried")
	}
	view.Frame()
	app.followAgent(app.aiChat, s, false)
	view.Frame()
	if app.aiChat.diagnose || app.aiChat.question != "disk space" || requests.Load() != 1 {
		t.Fatal("Ask not available", view.Texts())
	}
}

func TestAgentEvidenceFollowUp(t *testing.T) {
	app, pane, calls := agentDiskFixture(t)
	server := agentTestModel(t, "filesystem", "No inodes left [E1]")
	defer server.Close()
	enableTestAI(t, app, server.URL)
	task := beginAgentTest(t, app, pane, sshproxy.AgentScope{Path: "/"}, true)
	waitAgentState(t, task, agentFinished)
	view := ui.NewTester(app.View, 1280, 820)
	view.Frame()
	clickNavigation(t, view, "E1 · 容量和 inode")
	view.Frame()
	if _, ok := view.Find("检查依据 E1"); !ok {
		t.Fatal(view.Texts())
	}
	saveWorkspaceFrame(t, view, "agent-evidence.png")
	clickNavigation(t, view, "继续排查")
	view.Frame()
	d := app.aiChat
	if pane.agent != nil || d == nil || !d.diagnose || len(d.attachments.items) != 1 || !d.useTurn[0] {
		t.Fatal("lost selected context", view.Texts())
	}
	d.question = "现在正常了吗？"
	app.newAgentReview(d)
	if d.review == nil || d.review.auto || d.review.plan.scope.Path != "/" || !strings.Contains(d.preview, "No inodes left") || calls.Load() != 1 {
		t.Fatal("unexpected approval inheritance", view.Texts(), d.err)
	}
}

func TestAgentWorkspaceWithDrawerAndMonitor(t *testing.T) {
	app, pane := connectedFixture(t, agentLoadFixture(t))
	model := agentTestModel(t, "?Which service?")
	defer model.Close()
	enableTestAI(t, app, model.URL)
	_, _, files := transferPanelFixture()
	app.runUI(func() { files.live = pane.conn.liveSession(); pane.remoteFiles = files })
	view := ui.NewTester(app.View, 960, 640)
	clickNavigation(t, view, "a.txt")
	task := beginAgentTest(t, app, pane, sshproxy.AgentScope{}, false)
	waitAgentState(t, task, agentClarify)
	view.Frame()
	if app.chatDocked() || pane.remoteFiles != files || !view.HasText("Which service?") {
		t.Fatal(view.Texts())
	}
	clickNavigation(t, view, "收起 AI 对话")
	view.Frame()
	if !view.Focused("文件列表") || files.selectedName != "a.txt" {
		t.Fatal("drawer lost focus")
	}
	clickNavigation(t, view, "资源监控")
	waitForDrawer(t, app, "monitor sample", func() bool { return app.monitor != nil && len(app.monitor.history) > 0 })
	monitor := app.monitor
	app.runUI(func() { app.lang = LangEn })
	view.SetSize(1280, 820)
	view.Frame()
	clickNavigation(t, view, "AI Diagnosis")
	view.Frame()
	if app.monitor != monitor || pane.remoteFiles != files || app.chatDocked() || pane.agent != task || task.snapshot().rounds != 1 || !view.HasText("Which service?") {
		t.Fatal(view.Texts())
	}
	clickNavigation(t, view, "Stop task")
	view.Frame()
	if task.snapshot().phase != agentFinished || task.snapshot().rounds != 1 {
		t.Fatal("changed task through navigation")
	}
}
