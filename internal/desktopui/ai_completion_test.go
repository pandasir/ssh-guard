package desktopui

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/ai"

	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

func TestAICompletionManualAndRemotePrefix(t *testing.T) {
	received := make(chan aiTestPayload, 4)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload aiTestPayload
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload.Messages) != 2 {
			t.Error("invalid completion request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		received <- payload
		command := "echo hello"
		if strings.HasPrefix(payload.Messages[1].Content, "docker ps") {
			command = "docker ps -a"
		}
		replyAI(w, "```sh\n"+command+"\n```")
	}))
	defer model.Close()
	server := newTestSSHServer(t, "fixture")
	server.snippetPrompt = true
	app, pane := connectedFixture(t, server)
	live := pane.conn.liveSession()
	enableTestAI(t, app, model.URL)
	view := ui.NewTester(app.View, 1050, 680)
	waitForDrawer(t, app, "empty command line", live.SnippetReady)
	send := func(d *terminalAI, want string) {
		t.Helper()
		clickNavigation(t, view, "预览")
		if !d.preview || d.request != nil || len(received) != 0 {
			t.Fatalf("premature request or missing preview: %v", view.Texts())
		}
		clickNavigation(t, view, "发送")
		waitCond(t, 3*time.Second, func() bool {
			view.Frame()
			return d.request == nil
		}, "completion reply")
		if d.candidate != want || len(received) != 1 {
			t.Fatalf("completion result %q, error %s, calls %d", d.candidate, d.err, len(received))
		}
		payload := <-received
		if payload.Messages[0].Content != ai.Complete.SystemPrompt(false) || payload.Messages[1].Content != d.text {
			t.Fatal("completion did not use the reviewed request")
		}
	}
	app.buildAppMenu("darwin").ItemByID(menuIDAIComplete).Click(nil, nil)
	view.Frame()
	if !view.Focused("命令前缀") {
		t.Fatal("command prefix field not focused", view.Texts())
	}
	view.Type("echo ")
	d := app.aiTerminal
	if _, patched := any(pane.term).(aiOutputReader); patched {
		waitForDrawer(t, app, "current output", func() bool { return app.canAttachTerminal(pane) })
		app.runUI(func() {
			app.addAIAttachment(pane, &d.attachments, aiAttachment{label: "工作目录", text: "/opt/fixture"})
		})
		if len(d.attachments.items) != 1 {
			t.Fatal("missing explicit attachment")
		}
		view.Frame()
	}
	send(d, "echo hello")
	if len(d.attachments.items) > 0 && !strings.Contains(d.text, "/opt/fixture") {
		t.Fatal("preview omitted the selected directory")
	}
	clickNavigation(t, view, "采纳")
	if d.completion.draft != "echo hello" || !view.Focused("补全草稿") || !live.SnippetReady() {
		t.Fatal("acceptance touched the PTY or failed to enter local editing")
	}
	clickNavigation(t, view, "填入")
	waitForDrawer(t, app, "guarded command draft", func() bool {
		text, ok := live.SnippetDraft()
		return ok && text == "echo hello│"
	})
	if strings.Contains(pane.term.Text(), "echo hello") || app.aiTerminal != nil {
		t.Fatal("fill sent a command before Enter")
	}
	view.Frame()
	view.Key(0, ui.KeyEscape)
	waitForDrawer(t, app, "released draft", live.SnippetReady)
	view.Type("docker p")
	waitForDrawer(t, app, "normal prefix", func() bool {
		line, _, ok := live.CommandPrefix()
		return ok && line == "docker p"
	})
	view.Frame()
	view.Key(0, ui.KeyRight)
	waitForDrawer(t, app, "history completion", func() bool {
		line, _, ok := live.CommandPrefix()
		return ok && line == "docker ps"
	})
	if len(received) != 0 {
		t.Fatal("ordinary history completion contacted the model")
	}
	app.runUI(app.openCommandPalette)
	view.Frame()
	view.Type("补全命令")
	view.Key(0, ui.KeyEnter)
	view.Frame()
	d = app.aiTerminal
	if d == nil || d.text != "" || d.completion == nil {
		t.Fatal("opening the palette action should leave the prefix empty")
	}
	clickNavigation(t, view, "使用当前输入")
	if d.text != "docker ps" || !d.completion.fromTerminal {
		t.Fatal("did not snapshot the active prompt")
	}
	send(d, "docker ps -a")
	if d.text != "docker ps" || view.HasText("填入") || view.HasText("采纳") {
		t.Fatal("carried a previous attachment or offered to overwrite remote input")
	}
	clickNavigation(t, view, "复制后缀")
	line, _, ok := live.CommandPrefix()
	if !ok || line != "docker ps" || view.Clipboard() != " -a" {
		t.Fatal("copy did not preserve the original input and exact suffix")
	}
	if _, err := live.Write([]byte("x\x7f")); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if app.aiTerminal != nil || d.candidate != "" {
		t.Fatal("editing and restoring the prefix retained a stale suggestion")
	}
}

func TestAICompletionRejectionAndGuard(t *testing.T) {
	server := newTestSSHServer(t, "fixture")
	server.snippetPrompt = true
	app, pane := connectedFixture(t, server)
	live := pane.conn.liveSession()
	enableTestAI(t, app, "http://127.0.0.1:9899/v1")
	waitForDrawer(t, app, "idle prompt", live.SnippetReady)
	app.runUI(func() {
		pane.workspace.syncInput.Store(true)
		app.completeCommand()
		if app.aiTerminal != nil {
			t.Fatal("synchronized input accepted completion")
		}
		pane.workspace.syncInput.Store(false)
		app.completeCommand()
		d := app.aiTerminal
		d.text = "echo "
		app.previewAI(d)
		d.text = "other"
		if app.previewAI(d) || d.err == "" {
			t.Fatal("edited preview replaced the original prefix")
		}
		d.text = "echo "
		for _, command := range []string{"echo ", "printf abc", "echo a\necho b", "echo \x1b[31m", "echo ⟦HOST_1⟧"} {
			raw := "```sh\n" + command + "\n```"
			d.reply, d.candidate = ai.ParseReply(raw)
			app.checkAICompletionReply(d, raw)
			if d.candidate != "" {
				t.Fatalf("invalid suggestion %q accepted", command)
			}
		}
		app.closeTerminalAI()
		app.completeCommand()
		d = app.aiTerminal
		d.text = "rm "
		app.previewAI(d)
		d.candidate = "rm -rf /"
	})
	view := ui.NewTester(app.View, 960, 640)
	clickNavigation(t, view, "采纳")
	clickNavigation(t, view, "填入")
	waitForDrawer(t, app, "hard block", func() bool { return pane.snippet == nil })
	logs, err := app.store.ListAuditLogs(30)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range logs {
		if row.EventType == "BLOCKED_CMD" && !strings.Contains(row.Detail, "rm -rf") && live.SnippetReady() {
			return
		}
	}
	t.Fatal("missing redacted hard-block audit")
}

func TestAICompletionNoSensitivePrefix(t *testing.T) {
	server := newTestSSHServer(t, "fixture")
	server.snippetPrompt = true
	app, pane := connectedFixture(t, server)
	live := pane.conn.liveSession()
	enableTestAI(t, app, "http://127.0.0.1:9899/v1")
	waitForDrawer(t, app, "idle prompt", live.SnippetReady)
	for _, command := range []string{"API_KEY=private", "echo 10.1.2.3", "echo safe"} {
		if _, err := live.Write([]byte(command)); err != nil {
			t.Fatal(err)
		}
		app.runUI(func() {
			if command == "echo safe" {
				app.termPrefs.DisableHistory = true
				app.applyHistoryPreference()
			}
			app.completeCommand()
			if app.aiTerminal == nil || app.completionPrefix(app.aiTerminal) != "" {
				t.Fatal("unavailable input offered as a prefix")
			}
			app.closeTerminalAI()
		})
		if _, err := live.Write([]byte("\r")); err != nil {
			t.Fatal(err)
		}
		waitForDrawer(t, app, "fresh prompt", live.SnippetReady)
	}
}

func TestAICompletionPromptReplacement(t *testing.T) {
	server := newTestSSHServer(t, "fixture")
	shell := make(chan ssh.Channel, 1)
	server.shellHandler = func(ch ssh.Channel) {
		shell <- ch
		_, _ = io.Copy(io.Discard, ch)
	}
	app, pane := connectedFixture(t, server)
	live := pane.conn.liveSession()
	enableTestAI(t, app, "http://127.0.0.1:9899/v1")
	ch := <-shell
	if _, err := ch.Write([]byte("ops$ ")); err != nil {
		t.Fatal(err)
	}
	waitForDrawer(t, app, "ordinary prompt", func() bool {
		_, _, ok := live.CommandPrefix()
		return ok
	})
	if _, err := live.Write([]byte("private-answer")); err != nil {
		t.Fatal(err)
	}
	app.runUI(func() {
		app.completeCommand()
		if app.aiTerminal == nil || app.completionPrefix(app.aiTerminal) != "" {
			t.Fatal("a prompt-shaped string exposed user input")
		}
		app.closeTerminalAI()
	})
	const prompt = "\x1b]133;A\aops$ \x1b]133;B\a"
	if _, err := ch.Write([]byte(prompt)); err != nil {
		t.Fatal(err)
	}
	waitForDrawer(t, app, "confirmed prompt", live.SnippetReady)
	app.runUI(app.completeCommand)
	review := app.aiTerminal
	if review == nil {
		t.Fatal("missing completion dialog")
	}
	if _, err := ch.Write([]byte(prompt)); err != nil {
		t.Fatal(err)
	}
	waitForDrawer(t, app, "stale prompt", func() bool { return !app.currentAI(review) })
	app.runUI(app.closeTerminalAI)
	if _, err := ch.Write([]byte("\x1b[?1049h")); err != nil {
		t.Fatal(err)
	}
	waitForDrawer(t, app, "full-screen program", func() bool { return !live.SnippetReady() })
	app.runUI(app.completeCommand)
	if app.aiTerminal != nil {
		t.Fatal("full-screen application exposed a completion target")
	}
}

func TestAIRecentOutputOnReusedTerminal(t *testing.T) {
	server := newTestSSHServer(t, "fixture")
	var connections atomic.Int32
	server.shellHandler = func(ch ssh.Channel) {
		text := "first-private\r\n"
		if connections.Add(1) > 1 {
			text = "second-only\r\n"
		}
		_, _ = ch.Write([]byte(text))
		_, _ = io.Copy(io.Discard, ch)
	}
	app, pane := connectedFixture(t, server)
	reader, ok := any(pane.term).(aiOutputReader)
	if !ok {
		t.Skip("requires the MyGo output patch")
	}
	waitForDrawer(t, app, "first output", func() bool { return strings.Contains(pane.term.Text(), "first-private") })
	if got, err := reader.RecentLines(100, 4096); err != nil || got != "first-private" {
		t.Fatalf("first connection contains status output: %q, %v", got, err)
	}
	app.runUI(func() {
		app.reconnectTab(pane)
		if reader.OutputReady() {
			t.Fatal("output stayed available while reconnecting")
		}
	})
	waitForDrawer(t, app, "second output", func() bool {
		return pane.status == "connected" && strings.Contains(pane.term.Text(), "second-only")
	})
	if got, err := reader.RecentLines(100, 4096); err != nil || got != "second-only" {
		t.Fatalf("second connection contains stale output: %q, %v", got, err)
	}
	if !strings.Contains(pane.term.Text(), "first-private") {
		t.Fatal("reconnect damaged visible scrollback")
	}
}
