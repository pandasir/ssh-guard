package desktopui

import (
	"context"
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
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

func enableTestAI(t *testing.T, app *App, base string) store.AISettings {
	t.Helper()
	settings, err := app.store.AISettings(t.Context(), app.vault)
	if err != nil {
		t.Fatal(err)
	}
	settings.BaseURL, settings.Model, settings.Policy = base, "test-model", ai.Allow
	if err = app.store.SaveAISettings(t.Context(), app.vault, settings, nil, true); err != nil {
		t.Fatal(err)
	}
	app.runUI(app.reloadAIEnabled)
	saved, err := app.store.AISettings(t.Context(), app.vault)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func localAIFixture(t *testing.T) (*App, *SessionTab, *ui.Tester) {
	t.Helper()
	app := newUnlockedTestApp(t)
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	opts := terminal.Options{Conn: newBlockedReplayConn(), NoBlink: true}
	app.addTerminalAIMenu(&opts, 1, 1)
	term, err := terminal.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	pane := &SessionTab{id: 1, kind: tabKindLocal, term: term, localGen: 1, status: "connected", title: "本地终端"}
	app.addWorkspaceTab(pane)
	return app, pane, ui.NewTester(app.View, 960, 640)
}

func TestAIWorkspaceFocusAndSelection(t *testing.T) {
	app, pane, view := localAIFixture(t)
	app.platform = "darwin/arm64"
	view.Key(ui.Super, ui.KeyI)
	if app.aiTerminal != nil {
		t.Fatal("assistant opened before opt-in")
	}
	enableTestAI(t, app, "http://127.0.0.1:9899/v1")
	for _, tt := range []struct {
		platform, lang, field, accel string
		mods                         ui.Modifiers
	}{
		{"darwin/arm64", LangZhCN, "输入需求", "Cmd+I", ui.Super},
		{"windows", LangEn, "Describe the command", "Ctrl+Alt+I", ui.Ctrl | ui.Alt},
		{"linux", LangZhCN, "输入需求", "Ctrl+Alt+I", ui.Ctrl | ui.Alt},
	} {
		app.platform, app.lang = tt.platform, tt.lang
		view.Frame()
		if it := app.buildAppMenu(tt.platform).ItemByID(menuIDGenerateCommand); it == nil || it.Accelerator != tt.accel {
			t.Fatal(tt.platform, "missing menu shortcut")
		}
		view.Key(tt.mods, ui.KeyI)
		view.Frame()
		if app.aiTerminal == nil || !view.Focused(tt.field) || view.Focused("Terminal") {
			t.Fatalf("%s focus %v", tt.platform, view.Texts())
		}
		view.Type("example")
		for range 6 {
			view.Key(ui.Shift, ui.KeyTab)
			if view.Focused("Terminal") {
				t.Fatal("Shift+Tab escaped the assistant")
			}
		}
		view.Key(0, ui.KeyEscape)
		view.Frame()
		if app.aiTerminal != nil || !view.Focused("Terminal") {
			t.Fatal(tt.platform, "escape did not return focus")
		}
		view.Key(ui.Ctrl, ui.KeyI)
		if app.aiTerminal != nil {
			t.Fatal("Ctrl+I was intercepted")
		}
	}
	app.showHostInventory()
	view.Frame()
	view.Key(ui.Ctrl|ui.Alt, ui.KeyI)
	view.Frame()
	if app.aiTerminal == nil {
		t.Fatal("assistant did not open from search")
	}
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if !view.Focused("搜索主机") {
		t.Fatal("did not restore the initiating search field")
	}
	app.focusTerminalPane(pane)
	view.Frame()
	app.openTerminalAI(ai.Diagnose, strings.Repeat("x", ai.MaxTextBytes+1))
	if app.aiTerminal != nil || len(app.pendingToasts) == 0 {
		t.Fatal("oversized selection should be left available for re-selection")
	}
	if _, ok := any(pane.term).(interface{ SelectionText() (string, bool) }); !ok {
		t.Skip("selection requires patched MyGo")
	}
	pane.term.Feed([]byte("bind failed 10.0.0.1:80\r\n"))
	view.Frame()
	view.SetClipboard("clipboard-private")
	if err := view.RightClick("Terminal"); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem("Select All"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if err := view.RightClick("Terminal"); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem("AI 分析", "分析报错"); err != nil {
		t.Fatal(err, view.Menu())
	}
	view.Frame()
	if d := app.aiTerminal; d == nil || !d.preview || d.task != ai.Diagnose || !strings.Contains(d.text, "bind failed") ||
		strings.Contains(d.text, "10.0.0.1") || view.Clipboard() != "clipboard-private" {
		t.Fatal("wrong preview", view.Texts())
	}
	view.Key(0, ui.KeyEscape)
	view.Key(ui.Ctrl|ui.Shift, ui.KeyK)
	view.Type("分析影响")
	view.Key(0, ui.KeyEnter)
	view.Frame()
	if d := app.aiTerminal; d == nil || d.task != ai.Impact {
		t.Fatal("palette failed", view.Texts())
	}
	app.tofuOpen = true
	view.Frame()
	if app.aiTerminal != nil {
		t.Fatal("assistant retained focus over trust prompt")
	}
}

type aiTestPayload struct {
	Messages []struct{ Role, Content string }
	Model    string
	Stream   bool
}

func replyAI(w http.ResponseWriter, reply string) {
	data, _ := json.Marshal(reply)
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", data)
}

func TestAIReviewToGuardedSSH(t *testing.T) {
	cases := []struct {
		task                                ai.Task
		input, system, explanation, command string
	}{
		{ai.Explain, "cat access.log | sort > report.txt", "redirections", "排序结果会覆盖 report.txt。", "sort access.log"},
		{ai.Diagnose, "bind 10.0.0.1:80 failed\nAuthorization: Bearer private", "hypotheses", "检查端口占用。", "ss -ltn 'sport = :80'"},
		{ai.Impact, "find /var/log -name '*.log' -mtime +7 -delete", "read-only preview", "先核对匹配的日志。", "find /var/log -name '*.log' -mtime +7 -print"},
		{ai.Generate, "列出大于 100 MiB 的文件", "Suggest one", "在 GNU find 中按大小筛选。", "find . -type f -size +100M -print"},
	}
	received := make(chan aiTestPayload, 5)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var message aiTestPayload
		if err := json.NewDecoder(r.Body).Decode(&message); err != nil {
			t.Error(err)
			return
		}
		received <- message
		for _, tc := range cases {
			if len(message.Messages) == 2 && strings.Contains(message.Messages[0].Content, tc.system) {
				replyAI(w, tc.explanation+"\n```sh\n"+tc.command+"\n```")
				return
			}
		}
		http.Error(w, "unknown task", http.StatusBadRequest)
	}))
	defer model.Close()
	ssh := newTestSSHServer(t, "fixture")
	ssh.snippetPrompt = true
	app, pane := connectedFixture(t, ssh)
	live := pane.conn.liveSession()
	waitForDrawer(t, app, "idle SSH prompt", live.SnippetReady)
	enableTestAI(t, app, model.URL)
	view := ui.NewTester(app.View, 960, 640)
	for _, tt := range cases {
		if tt.task == ai.Generate {
			app.buildAppMenu("darwin").ItemByID(menuIDGenerateCommand).Click(nil, nil)
			view.Frame()
			view.Type(tt.input)
			clickNavigation(t, view, "预览")
		} else {
			app.runUI(func() { app.openTerminalAI(tt.task, tt.input) })
		}
		view.Frame()
		d := app.aiTerminal
		if d == nil || !d.preview || len(received) > 0 {
			t.Fatal("missing preview or request sent early", view.Texts())
		}
		if tt.task == ai.Generate {
			view.Type(" token=private")
			clickNavigation(t, view, "发送")
			if d.request != nil || strings.Contains(d.text, "private") || !strings.Contains(d.text, "⟦REDACTED⟧") {
				t.Fatal("edited preview was not redacted again")
			}
		}
		approved := d.text
		clickNavigation(t, view, "发送")
		waitCond(t, 4*time.Second, func() bool { view.Frame(); return d.request == nil }, "AI response")
		if d.candidate != tt.command || d.reply != tt.explanation || d.err != "" || len(received) != 1 {
			t.Fatalf("bad response %q, %v", d.err, view.Texts())
		}
		req := <-received
		if !req.Stream || req.Model != "test-model" || len(req.Messages) != 2 || req.Messages[0].Role != "system" ||
			!strings.Contains(req.Messages[0].Content, tt.system) || req.Messages[1].Content != approved ||
			strings.Contains(approved, "private") || strings.Contains(approved, "10.0.0.1") {
			t.Fatalf("incorrect payload for %s", tt.task)
		}
		clickNavigation(t, view, "复制")
		if view.Clipboard() != tt.command {
			t.Fatal("copy did not preserve the command")
		}
		switch tt.task {
		case ai.Generate:
			clickNavigation(t, view, "填入")
			waitForDrawer(t, app, "AI draft", func() bool { cmd, ok := live.SnippetDraft(); return ok && cmd == tt.command+"│" })
			if strings.Contains(pane.term.Text(), tt.command) {
				t.Fatal("sent before enter")
			}
		case ai.Impact:
			clickNavigation(t, view, "保存片段")
			view.Frame()
			if app.snippets == nil || app.snippets.form == nil || app.snippets.form.command != tt.command || len(app.snippets.entries) != 0 {
				t.Fatal("snippet should require confirmation")
			}
			view.Type("预览日志")
			clickNavigation(t, view, "保存片段")
			if len(app.snippets.entries) != 1 || app.snippets.entries[0].HostID != pane.host.ID {
				t.Fatal("missing saved host snippet", view.Texts())
			}
			app.runUI(app.closeSnippetPanel)
		default:
			view.Key(0, ui.KeyEscape)
		}
		view.Frame()
	}
}

func pendingModel(starts, stops *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		starts.Add(1)
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"pending\"}}]}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			stops.Add(1)
		case <-time.After(5 * time.Second):
		}
	}))
}

func TestAIStopInvalidateAndLock(t *testing.T) {
	var starts, stops atomic.Int32
	srv := pendingModel(&starts, &stops)
	defer srv.Close()
	app, pane, view := localAIFixture(t)
	cfg := enableTestAI(t, app, srv.URL)
	for i := int32(1); i <= 3; i++ {
		app.openTerminalAI(ai.Explain, "df -h")
		d := app.aiTerminal
		view.Frame()
		clickNavigation(t, view, "发送")
		waitCond(t, 3*time.Second, func() bool { view.Frame(); return d != nil && d.reply == "pending" }, "partial reply")
		switch i {
		case 1:
			clickNavigation(t, view, "停止生成")
			if !d.stopped || d.request != nil || d.candidate != "" {
				t.Fatal("a partial result survived stop")
			}
			clickNavigation(t, view, "重新预览")
			cfg.Model = "changed"
			if err := app.store.SaveAISettings(context.Background(), app.vault, cfg, nil, false); err != nil {
				t.Fatal(err)
			}
			clickNavigation(t, view, "发送")
		case 2:
			pane.localGen++
			view.Frame()
		case 3:
			app.runUI(func() { app.LockVault("test") })
		}
		waitCond(t, time.Second, func() bool { return stops.Load() == i }, "model stream cancelled")
		if starts.Load() != i || app.aiTerminal != nil || d.text != "" || d.reply != "" || d.request != nil {
			t.Fatal("stale state or duplicate request")
		}
	}
}

func TestAIStreamBoundToSSHConnection(t *testing.T) {
	var starts, stops atomic.Int32
	srv := pendingModel(&starts, &stops)
	defer srv.Close()
	app, first := connectedFixture(t, newTestSSHServer(t, "fixture"))
	enableTestAI(t, app, srv.URL)
	app.runUI(func() { app.splitTerminalPane(first, first.host.ID, false) })
	second := app.activeSessionTab()
	waitForDrawer(t, app, "second connection", func() bool { return second != first && second.status == "connected" })
	for i := int32(1); i <= 4; i++ {
		var review *terminalAI
		app.runUI(func() {
			app.openTerminalAI(ai.Diagnose, "worker: failure")
			review = app.aiTerminal
			if review == nil || strings.Contains(review.text, "worker") {
				t.Fatal("missing host redaction")
			}
			app.sendAI(review)
		})
		waitCond(t, 3*time.Second, func() bool { return starts.Load() == i }, "request started")
		switch i {
		case 1:
			app.runUI(func() { app.focusTerminalPane(first) })
		case 2:
			app.runUI(func() { app.reconnectTab(first) })
			waitForDrawer(t, app, "new connection", func() bool { return first.status == "connected" })
		case 3:
			app.runUI(func() { app.openVaultDialog(vaultRotate); app.closeVaultDialog() })
		case 4:
			app.Shutdown()
		}
		waitCond(t, 3*time.Second, func() bool { return stops.Load() == i }, "stale stream stopped")
		if review.request != nil || review.reply != "" || review.text != "" || app.aiTerminal != nil {
			t.Fatal("stale AI context retained")
		}
	}
}

func TestAIHostMoveInvalidatesPreview(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))
	defer srv.Close()
	app, pane := connectedFixture(t, newTestSSHServer(t, "fixture"))
	settings := enableTestAI(t, app, srv.URL)
	if err := app.store.SaveHostLabel(store.GroupLabel, 0, "prod/db"); err != nil {
		t.Fatal(err)
	}
	groups, err := app.store.ListHostLabels(store.GroupLabel)
	if err != nil || len(groups) != 2 {
		t.Fatal("expected two groups", err)
	}
	settings.Groups[groups[0].ID] = ai.Disabled
	settings.Hosts[pane.host.ID] = ai.Allow
	if err := app.store.SaveAISettings(t.Context(), app.vault, settings, nil, false); err != nil {
		t.Fatal(err)
	}
	app.runUI(func() { app.openTerminalAI(ai.Explain, "df -h") })
	preview := app.aiTerminal
	if preview == nil {
		t.Fatal("no preview on ungrouped host")
	}
	// Simulate an inventory change made elsewhere while this pane is still active.
	writer, err := app.store.NewCredentialWriter(app.vault)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.UpdateHostLabels(t.Context(), []int64{pane.host.ID}, store.HostLabelChange{GroupID: &groups[1].ID}); err != nil {
		t.Fatal(err)
	}
	app.runUI(func() {
		app.sendAI(preview)
		if app.aiTerminal != nil || preview.text != "" || preview.request != nil {
			t.Fatal("old review survived a group change")
		}
		app.openTerminalAI(ai.Explain, "df -h")
		if app.aiTerminal != nil || calls.Load() != 0 {
			t.Fatal("per-host allow overrode a disabled ancestor")
		}
	})
}
