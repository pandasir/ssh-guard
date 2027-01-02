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

	"ssh-guard/internal/ai"

	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

func TestChatRetainsOnlyBoundedTurns(t *testing.T) {
	var h paneConversation
	for i := range 10 {
		h.remember(fmt.Sprint(i), "reply")
	}
	if len(h.turns) != 8 || h.turns[0].question != "2" {
		t.Fatal("lost newest turns")
	}
	full := strings.Repeat("x", ai.MaxTextBytes)
	for range 3 {
		h.remember(full, full)
	}
	if len(h.turns) != 2 {
		t.Fatalf("got %d turns at byte limit", len(h.turns))
	}
	h.remember("e", "e")
	if len(h.turns) != 2 || h.turns[0].answer != full {
		t.Fatal("eviction broke a complete turn")
	}
}

func TestChatPreviewEditsAndAlternateScreen(t *testing.T) {
	app, pane, view := localAIFixture(t)
	if _, ok := any(pane.term).(aiOutputReader); !ok {
		t.Skip("requires repository MyGo patch")
	}
	enableTestAI(t, app, "http://127.0.0.1:11434/v1")
	app.toggleAIChat()
	view.Frame()
	d := app.aiChat
	d.question = "What happened on 192.0.2.10?"
	app.addAIAttachment(pane, &d.attachments, aiAttachment{label: "Output", text: "192.0.2.10 failed"})
	app.previewChat(d)
	original := d.preview
	view.Frame()
	clickNavigation(t, view, "返回修改")
	clickNavigation(t, view, "预览")
	if d.preview != original || strings.Count(d.preview, "⟦HOST_1⟧") != 2 {
		t.Fatal("aliases diverged", d.preview)
	}
	clickNavigation(t, view, "返回修改")
	clickNavigation(t, view, "移除Output")
	if len(d.attachments.items) != 0 {
		t.Fatal("attachment retained after removal")
	}
	app.dismissAIChat()
	app.openTerminalAI(ai.Explain, "df -h")
	review := app.aiTerminal
	if review == nil {
		t.Fatal("missing selection review")
	}
	pane.term.Feed([]byte("\x1b[?1049h"))
	if app.checkAIReview(review) {
		t.Fatal("selection survived alternate screen")
	}
	view.Frame()
	if app.aiTerminal != nil {
		t.Fatal("stale selection retained")
	}
}

func TestAIRecentOutputChecksSecretBoundaries(t *testing.T) {
	app, pane, view := localAIFixture(t)
	if _, ok := any(pane.term).(aiOutputReader); !ok {
		t.Skip("requires repository MyGo patch")
	}
	enableTestAI(t, app, "http://127.0.0.1:11434/v1")
	app.toggleAIChat()
	view.Frame()
	d := app.aiChat
	for _, tc := range []struct{ name, output string }{
		{"yaml", "token: |\r\n  sample-value\r\ncompleted"},
		{"folded header", "Authorization: Bearer\r\n  part-one\r\n  sample-value\r\ncompleted"},
		{"private key", "-----BEGIN " + "PRIVATE KEY-----\r\npart-one\r\nsample-value\r\npart-three"},
		{"quoted", "token = \"\"\"first\r\nsecond\r\nsample-value\r\nlast"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pane.term.Feed([]byte("\x1b[H\x1b[2J\x1b[3J" + tc.output + "\r\n"))
			d.attachments = aiAttachments{lines: "2"}
			app.addRecentOutput(pane, &d.attachments)
			if len(d.attachments.items) != 0 || d.attachments.err != app.aiRequestError(ai.ErrSensitive) {
				t.Fatal("accepted an incomplete credential or lost the reason", d.attachments.err)
			}
		})
	}
	pane.term.Feed([]byte("\x1b[H\x1b[2J\x1b[3Jtoken: |\r\n  sample-value\r\ncompleted\r\n"))
	d.attachments = aiAttachments{lines: "1"}
	app.addRecentOutput(pane, &d.attachments)
	d.question = "explain"
	app.previewChat(d)
	if len(d.attachments.items) != 1 || d.attachments.items[0].text != "completed" || !strings.HasSuffix(d.preview, "completed") || strings.Contains(d.preview, "sample-value") {
		t.Fatal("safe output lost or prior context included in preview", d.err)
	}
}

func TestAITerminalSelectionChecksSecretBoundaries(t *testing.T) {
	app, pane, view := localAIFixture(t)
	if _, ok := any(pane.term).(aiOutputReader); !ok {
		t.Skip("requires repository MyGo patch")
	}
	enableTestAI(t, app, "http://127.0.0.1:11434/v1")
	view.Frame()
	pane.term.Feed([]byte("token: |\r\n  sample-value\r\ncompleted\r\n"))
	view.Frame()
	box, ok := view.Find("Terminal")
	if !ok {
		t.Fatal("missing terminal")
	}
	cols, rows := pane.term.Size()
	x := box.X + box.W/float32(cols)*4
	y := box.Y + box.H/float32(rows)*1.5
	view.Press(x, y)
	view.Move(x+40, y)
	view.Release(x+40, y)
	selected := terminalSelection(pane.term)
	if len(selected) < 2 || !strings.Contains("sample-value", selected) {
		t.Fatalf("expected a selection inside the value, got %q", selected)
	}
	if err := view.RightClick("Terminal"); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem("AI 分析", "分析报错"); err != nil {
		t.Fatal(err)
	}
	if app.aiTerminal != nil || terminalSelection(pane.term) != selected {
		t.Fatal("selection reached assistant or was changed by validation")
	}
	app.toggleAIChat()
	view.Frame()
	clickNavigation(t, view, "添加上下文")
	if err := view.ChooseMenuItem("终端选区"); err != nil {
		t.Fatal(err)
	}
	if at := app.aiChat.attachments; len(at.items) != 0 || at.err != app.aiRequestError(ai.ErrSensitive) {
		t.Fatal("partial credential accepted as an attachment", at.err)
	}
}

func TestChatFocusAndLayout(t *testing.T) {
	app, pane, view := localAIFixture(t)
	pane.term.Feed([]byte("fixture output\r\n"))
	if app.aiChat != nil || pane.conversation != nil {
		t.Fatal("chat opened by default")
	}
	enableTestAI(t, app, "http://127.0.0.1:11434/v1")
	for _, tc := range []struct {
		width                        int
		platform, lang, title, field string
		dock                         bool
	}{
		{960, "darwin/arm64", LangZhCN, "AI 对话", "输入问题", false},
		{1360, "windows", LangEn, "AI Chat", "Ask a question", true},
		{960, "linux", LangEn, "AI Chat", "Ask a question", false},
	} {
		app.platform, app.lang = tc.platform, tc.lang
		view.SetSize(tc.width, 640)
		view.Frame()
		menu := app.buildAppMenu(tc.platform)
		item := menu.ItemByID(menuIDAIChat)
		if item == nil || item.Label != tc.title || item.Accelerator != "" || menu.ItemByID(menuIDSyncInput).Accelerator != menuShortcut(tc.platform, "Cmd+Shift+I", "Ctrl+Shift+I") {
			t.Fatal("missing menu or changed sync shortcut")
		}
		item.Click(nil, nil)
		view.Frame()
		if app.aiChat == nil || app.chatDocked() != tc.dock || !view.Focused(tc.field) || view.Focused("Terminal") {
			t.Fatal("wrong initial focus", tc.platform, view.Texts())
		}
		view.Type("explain this")
		if app.aiChat.question != "explain this" || app.aiChat.request != nil {
			t.Fatal("unexpected request or lost text")
		}
		saveWorkspaceFrame(t, view, "chat-"+tc.platform[:3]+".png")
		view.Key(0, ui.KeyEscape)
		view.Frame()
		if app.aiChat != nil || !view.Focused("Terminal") {
			t.Fatal("Escape did not return focus", tc.platform, view.Texts())
		}
	}
	app.showHostInventory()
	view.Frame()
	clickNavigation(t, view, "Command Palette")
	view.Frame()
	view.Type("AI Chat")
	view.Key(0, ui.KeyEnter)
	view.Frame()
	if app.aiChat == nil || !view.Focused("Ask a question") {
		t.Fatal("palette did not open chat", view.Texts())
	}
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if !app.hostSearchFocused() {
		t.Fatal("search lost focus")
	}
	app.focusTerminalPane(pane)
	app.toggleAIChat()
	pane.conversation.remember("Q", "A")
	app.tofuOpen = true
	view.Frame()
	if app.aiChat != nil {
		t.Fatal("security prompt lost priority")
	}
	app.tofuOpen = false
	pane.localGen++
	app.toggleAIChat()
	if len(pane.conversation.turns) != 0 {
		t.Fatal("old conversation survived restart")
	}
	app.runUI(func() { app.LockVault("test") })
	if app.aiChat != nil || pane.conversation != nil {
		t.Fatal("lock retained turns")
	}
}

func TestChatReplyPreservesActiveTerminalFocus(t *testing.T) {
	app, pane, view := localAIFixture(t)
	enableTestAI(t, app, "http://127.0.0.1:11434/v1")
	view.SetSize(1360, 760)
	app.toggleAIChat()
	view.Frame()
	d := app.aiChat
	d.question = "Help"
	app.previewChat(d)
	req := &aiRequest{cancel: func() {}}
	d.request = req
	view.Frame()
	clickNavigation(t, view, "Terminal")
	view.Frame()
	if !view.Focused("Terminal") || !app.terminalShouldAutoFocus(pane) {
		t.Fatal("terminal did not receive focus")
	}
	req.output.WriteString("answer")
	req.done = true
	view.Frame()
	if len(pane.conversation.turns) != 1 || !view.Focused("Terminal") {
		t.Fatal("model response took terminal focus")
	}
}

func TestChatExplicitSourcesAndFollowup(t *testing.T) {
	app, pane, view := localAIFixture(t)
	if _, ok := any(pane.term).(aiOutputReader); !ok {
		t.Skip("requires repository MyGo patch")
	}
	messages := make(chan aiTestPayload, 4)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload aiTestPayload
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
			return
		}
		messages <- payload
		replyAI(w, "核对监听端口。\napi_key=masked-test-value")
	}))
	defer model.Close()
	enableTestAI(t, app, model.URL)
	pane.term.Feed([]byte("line outside\r\nport unavailable on 10.1.2.3\r\n"))
	view.Frame()
	app.toggleAIChat()
	view.Frame()
	d := app.aiChat
	view.Type("为什么失败？")
	clickNavigation(t, view, "添加上下文")
	if err := view.ChooseMenuItem("最近输出…"); err != nil {
		t.Fatal(err, view.Menu())
	}
	d.attachments.lines = "1"
	view.Frame()
	clickNavigation(t, view, "加入")
	if len(d.attachments.items) != 1 {
		t.Fatalf("missing output: %s", d.attachments.err)
	}
	pane.term.Feed([]byte("later output\r\n"))
	clickNavigation(t, view, "预览")
	first := d.preview
	if !strings.Contains(first, "port unavailable") || strings.Contains(first, "10.1.2.3") || strings.Contains(first, "outside") || strings.Contains(first, "later") || len(messages) != 0 {
		t.Fatalf("incorrect preview %q", first)
	}
	saveWorkspaceFrame(t, view, "chat-preview.png")
	submit := func() {
		t.Helper()
		approved := d.preview
		clickNavigation(t, view, "发送")
		waitCond(t, 4*time.Second, func() bool { view.Frame(); return d.request == nil }, "chat response")
		if d.err != "" || len(messages) != 1 {
			t.Fatal("missing response", d.err, view.Texts())
		}
		body := <-messages
		if len(body.Messages) != 2 || body.Messages[1].Content != approved {
			t.Fatal("request differed from reviewed snapshot")
		}
	}
	submit()
	if len(pane.conversation.turns) != 1 || len(d.attachments.items) != 0 || strings.Contains(pane.conversation.turns[0].answer, "masked-test-value") {
		t.Fatal("wrong retained data")
	}
	saveWorkspaceFrame(t, view, "chat-turns.png")
	view.Type("下一步呢？")
	clickNavigation(t, view, "预览")
	if d.preview != "下一步呢？" {
		t.Fatalf("unselected context %q", d.preview)
	}
	clickNavigation(t, view, "返回修改")
	clickNavigation(t, view, "引用对话 1")
	clickNavigation(t, view, "预览")
	if !strings.Contains(d.preview, "为什么失败") || !strings.Contains(d.preview, "核对监听端口") || strings.Contains(d.preview, "port unavailable") {
		t.Fatal("wrong turn selection", d.preview)
	}
	submit()
	clickNavigation(t, view, "清空对话")
	if len(pane.conversation.turns) != 0 {
		t.Fatal("clear failed")
	}
	d.question = strings.Repeat("x", ai.MaxTextBytes+1)
	app.previewChat(d)
	if d.err == "" || d.preview != "" || len(messages) > 0 {
		t.Fatal("oversize accepted")
	}
}

func TestChatSwitchCancelsAndIsolates(t *testing.T) {
	var starts, stops atomic.Int32
	model := pendingModel(&starts, &stops)
	defer model.Close()
	app, first := connectedFixture(t, newTestSSHServer(t, "fixture"))
	enableTestAI(t, app, model.URL)
	app.runUI(func() { app.splitTerminalPane(first, first.host.ID, false) })
	second := app.activeSessionTab()
	waitForDrawer(t, app, "split ready", func() bool { return first != second && second.status == "connected" })
	start := func() {
		app.runUI(func() {
			d := app.aiChat
			if d == nil {
				t.Fatal("missing chat panel")
			}
			d.question = "request"
			app.previewChat(d)
			app.sendChat(d)
			if d.request == nil {
				t.Fatal(d.err)
			}
		})
	}
	app.runUI(func() { app.toggleAIChat(); second.conversation.remember("on second", "reply") })
	start()
	waitCond(t, 3*time.Second, func() bool { return starts.Load() == 1 }, "started")
	app.runUI(func() {
		app.focusTerminalPane(first)
		if app.aiChat == nil || app.aiChat.pane != first || len(first.conversation.turns) != 0 || app.aiChat.request != nil {
			t.Fatal("conversation crossed panes")
		}
		app.focusTerminalPane(second)
		if len(second.conversation.turns) != 1 || app.aiChat.question != "" {
			t.Fatal("unsubmitted draft survived")
		}
	})
	waitCond(t, 3*time.Second, func() bool { return stops.Load() == 1 }, "cancel on switch")
	start()
	waitCond(t, 3*time.Second, func() bool { return starts.Load() == 2 }, "second request")
	app.runUI(func() { app.aiChat.stop(); app.dismissAIChat() })
	waitCond(t, 3*time.Second, func() bool { return stops.Load() == 2 }, "stop")
	app.runUI(func() {
		if len(second.conversation.turns) != 1 {
			t.Fatal("partial turn retained")
		}
		app.toggleAIChat()
		app.reconnectTab(second)
		if second.conversation != nil || app.aiChat != nil {
			t.Fatal("retained after reconnect")
		}
	})
}

func TestChatMetadataAndHistory(t *testing.T) {
	sshServer := newTestSSHServer(t, "fixture")
	var input atomic.Int64
	channel := make(chan ssh.Channel, 1)
	sshServer.shellHandler = func(ch ssh.Channel) {
		channel <- ch
		io.WriteString(ch, "\x1b]7;file:///srv/app\a\x1b]133;C\aok\r\n\x1b]133;D;7\a")
		buf := make([]byte, 128)
		for {
			n, err := ch.Read(buf)
			input.Add(int64(n))
			if err != nil {
				return
			}
		}
	}
	app, p := connectedFixture(t, sshServer)
	ch := <-channel
	if _, ok := any(p.term).(aiOutputReader); !ok {
		t.Skip("requires repository MyGo patch")
	}
	s := enableTestAI(t, app, "http://127.0.0.1:11434/v1")
	live := p.conn.liveSession()
	view := ui.NewTester(app.View, 1200, 740)
	waitForDrawer(t, app, "OSC metadata", func() bool {
		event, ok := live.LastCommandCompletion()
		return ok && event.HasCode && event.ExitCode == 7 && app.canAttachTerminal(p)
	})
	for _, line := range []string{"ls -la", "df -h"} {
		if err := app.store.AppendCommand(t.Context(), app.vault, p.host, []byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	app.runUI(func() { app.refreshHistory(p); app.toggleAIChat() })
	view.Frame()
	d := app.aiChat
	choose := func(option ...string) {
		t.Helper()
		view.Frame()
		clickNavigation(t, view, "添加上下文")
		if err := view.ChooseMenuItem(option...); err != nil {
			t.Fatal(err, view.Menu())
		}
		view.Frame()
	}
	choose("工作目录")
	choose("命令结果")
	entry := app.history.entries[0]
	choose("命令历史", entry.When.Format("01-02 15:04")+"  df -h")
	d.question = "check"
	app.previewChat(d)
	if !strings.Contains(d.preview, "/srv/app") || !strings.Contains(d.preview, "退出码 7") || !strings.Contains(d.preview, "df -h") || strings.Contains(d.preview, "ls -la") {
		t.Fatal("incorrect sources", d.preview, d.err)
	}
	if err := app.store.DeleteCommandHistory(t.Context(), app.vault, p.host, entry.ID); err != nil {
		t.Fatal(err)
	}
	app.sendChat(d)
	if d.request != nil || d.preview != "" {
		t.Fatal("cleared history sent")
	}
	io.WriteString(ch, "\x1b]133;C\a\x1b]133;D\a")
	waitForDrawer(t, app, "unknown exit", func() bool { event, ok := live.LastCommandCompletion(); return ok && !event.HasCode })
	choose("命令结果")
	app.previewChat(d)
	if !strings.Contains(d.preview, "未知") {
		t.Fatal(d.preview)
	}
	s.Hosts[p.host.ID] = ai.Disabled
	if err := app.store.SaveAISettings(t.Context(), app.vault, s, nil, false); err != nil {
		t.Fatal(err)
	}
	app.sendChat(d)
	if app.aiChat != nil || p.conversation != nil || input.Load() != 0 {
		t.Fatal("stale policy or unsolicited input")
	}
}

func TestChatCommandOutputSnapshot(t *testing.T) {
	server := newTestSSHServer(t, "fixture")
	channel := make(chan ssh.Channel, 1)
	server.shellHandler = func(ch ssh.Channel) {
		channel <- ch
		io.Copy(io.Discard, ch)
	}
	app, pane := connectedFixture(t, server)
	grid, ok := any(pane.term).(commandGrid)
	if !ok {
		t.Skip("requires repository MyGo patch")
	}
	enableTestAI(t, app, "http://127.0.0.1:11434/v1")
	view := ui.NewTester(app.View, 1200, 740)
	view.Frame()
	live := pane.conn.liveSession()
	ch := <-channel
	write := func(text string) {
		t.Helper()
		if _, err := io.WriteString(ch, text); err != nil {
			t.Fatal(err)
		}
	}
	const prompt = "\x1b]133;A\aops$ \x1b]133;B\a"
	write("\r\n" + prompt)
	// The same history text must still resolve to two different executions.
	for i, output := range []string{"\x1b[31mfirst failed\x1b[0m\r\n第二行", "next successful"} {
		waitForDrawer(t, app, "primary prompt", live.SnippetReady)
		if _, err := live.Write([]byte("uptime\r")); err != nil {
			t.Fatal(err)
		}
		write("uptime\r\n\x1b]133;")
		write("C\a" + output + "\r\n\x1b]133;D;" + fmt.Sprint(1-i) + "\x1b\\" + prompt)
		waitForDrawer(t, app, "identified command", func() bool {
			return len(live.RecentCommands()) == i+1 && len(app.history.entries) >= i+1 && strings.Contains(pane.term.Text(), []string{"第二行", "next successful"}[i])
		})
	}
	records := live.RecentCommands()
	if records[0].HistoryID == records[1].HistoryID || records[0].ID == records[1].ID {
		t.Fatal("identical commands collapsed")
	}
	if _, text, _, err := grid.CommandOutputContext(records[1].ID, 4, func(string) {}); err == nil || text != "" {
		t.Fatal("over-limit command output was truncated")
	}
	for i, want := range []string{"next successful", "first failed\n第二行"} {
		text, err := ai.ReadTerminalOutput(commandOutput{grid, records[i].ID}, 0)
		if err != nil || text != want {
			t.Fatalf("command %d: got %q, %v, screen %q", i, text, err, pane.term.Text())
		}
	}
	app.runUI(app.openAgent)
	view.Frame()
	clickNavigation(t, view, "添加上下文")
	label := records[1].CompletedAt.Format("15:04:05") + "  uptime · 退出码 1"
	if err := view.ChooseMenuItem("命令输出", label); err != nil {
		t.Fatal(err, view.Menu())
	}
	view.Frame()
	d := app.aiChat
	if len(d.attachments.items) != 1 || d.attachments.items[0].historyID != records[1].HistoryID {
		t.Fatalf("missing selected output %v %q", d.attachments.items, d.attachments.err)
	}
	write("unrelated later output\r\n")
	waitForDrawer(t, app, "later output", func() bool { return strings.Contains(pane.term.Text(), "unrelated later output") })
	app.runUI(func() {
		d.question = "why did this fail?"
		app.previewChat(d)
	})
	if !strings.Contains(d.preview, "uptime\n耗时 ") || !strings.Contains(d.preview, "退出码 1\nfirst failed\n第二行") || strings.Contains(d.preview, "successful") || strings.Contains(d.preview, "later") {
		t.Fatalf("wrong output attached %q, %s", d.preview, d.err)
	}
	pane.term.ClearScrollback()
	if text, err := ai.ReadTerminalOutput(commandOutput{grid, records[1].ID}, 0); err == nil || text != "" {
		t.Fatal("old bounds survived a clear")
	}
	if err := app.store.DeleteCommandHistory(t.Context(), app.vault, pane.host, records[1].HistoryID); err != nil {
		t.Fatal(err)
	}
	if app.validAIAttachments(pane, &d.attachments) {
		t.Fatal("deleted history attachment still authorized")
	}
	live.SetHistoryEnabled(false)
	live.SetHistoryEnabled(true)
	if len(live.RecentCommands()) != 0 {
		t.Fatal("history preference retained command associations")
	}
}
