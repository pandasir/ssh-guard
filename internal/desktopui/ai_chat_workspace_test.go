package desktopui

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"ssh-guard/internal/ai"

	"github.com/egoist/mygo/ui"
)

func TestChatPreservesFileDrawerTransferAndMonitor(t *testing.T) {
	server := newTestSSHServer(t, "fixture")
	server.execOutput = func(string) string {
		return "cpu 10 0 0 90 0 0 0 0\nMemTotal: 8000 kB\nMemAvailable: 3000 kB\n"
	}
	app, pane := connectedFixture(t, server)
	enableTestAI(t, app, "http://127.0.0.1:11434/v1")
	_, _, files := transferPanelFixture()
	app.runUI(func() {
		app.platform = "darwin/arm64"
		files.live = pane.conn.liveSession()
		pane.remoteFiles = files
	})
	view := ui.NewTester(app.View, 960, 640)
	clickNavigation(t, view, "a.txt")
	if files.selectedName != "a.txt" || !view.Focused("文件列表") {
		t.Fatal("fixture selection did not focus the file list")
	}
	view.Key(ui.Super, ui.KeyK)
	view.Type("AI 对话")
	view.Key(0, ui.KeyEnter)
	view.Frame()
	if app.aiChat == nil || app.aiChat.fromFiles != files || !view.Focused("输入问题") || files.keyboardFocused() {
		t.Fatal("chat did not take focus from the original drawer", view.Texts())
	}
	view.Type("diagnose")
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if app.aiChat != nil || !view.Focused("文件列表") || pane.remoteFiles != files || files.selectedName != "a.txt" {
		t.Fatal("closing chat lost file selection or list focus", view.Texts())
	}

	// The wide workspace can normally dock a chat. Keep the drawer at its
	// current width and its transfer alive while the chat overlays it.
	view.SetSize(1360, 820)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	task := files.beginTransferTask(cancel, false)
	progress := &activeTransfer{fileName: "a.txt", copied: 8, total: 10}
	files.transfer = progress
	view.Frame()
	before, ok := view.Find("Terminal")
	if !ok || !view.HasText("80%") {
		t.Fatal("missing terminal or transfer")
	}
	app.runUI(app.toggleAIChat)
	view.Frame()
	after, ok := view.Find("Terminal")
	if app.aiChat == nil || app.chatDocked() || !ok || before.W != after.W || before.H != after.H {
		t.Fatal("opening chat resized the terminal during transfer")
	}
	clickNavigation(t, view, "收起 AI 对话")
	view.Frame()
	if app.aiChat != nil || pane.remoteFiles != files || files.task != task || files.transfer != progress ||
		ctx.Err() != nil || files.confirmingClose() || !view.HasText("80%") || files.selectedName != "a.txt" {
		t.Fatal("chat disrupted the active transfer or file selection")
	}
	app.finishTransferTask(pane, files, task, false)
	files.transfer = nil
	view.Frame()
	clickNavigation(t, view, "资源监控")
	waitForDrawer(t, app, "first resource sample", func() bool { return app.monitor != nil && len(app.monitor.history) > 0 })
	view.Frame()
	clickNavigation(t, view, "暂停采样")
	monitor := app.monitor
	app.runUI(app.toggleAIChat)
	view.Frame()
	if app.aiChat == nil || app.chatDocked() || app.monitor != monitor {
		t.Fatal("chat replaced the active monitor")
	}
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if app.aiChat != nil || app.monitor != monitor || !monitor.paused.Load() || len(monitor.history) == 0 || !view.HasText("恢复采样") {
		t.Fatal("closing chat lost sample history or resumed a paused monitor")
	}
	clickNavigation(t, view, "关闭资源监控")
	if pane.remoteFiles != files || files.selectedName != "a.txt" {
		t.Fatal("returning from monitor lost the original drawer")
	}
}

func TestChatIsolatesConnectedHosts(t *testing.T) {
	app, first := connectedFixture(t, newTestSSHServer(t, "fixture"))
	enableTestAI(t, app, "http://127.0.0.1:11434/v1")
	writer, err := app.store.NewCredentialWriter(app.vault)
	if err != nil {
		t.Fatal(err)
	}
	host, err := app.store.GetHost(first.host.ID)
	if err != nil {
		t.Fatal(err)
	}
	host.ID, host.Name, host.Address = 0, "other", "second.example.org"
	id, err := writer.CreateHost(host)
	if err != nil {
		t.Fatal(err)
	}
	pin, err := app.store.GetKnownHost(first.host.ID)
	if err != nil {
		t.Fatal(err)
	}
	pin.HostID, pin.Address = id, host.Address
	if err := app.store.UpsertKnownHost(pin); err != nil {
		t.Fatal(err)
	}
	app.runUI(func() { app.connectHost(id) })
	waitForDrawer(t, app, "second host", func() bool {
		return app.activeSessionTab().host.ID == id && app.activeSessionTab().status == "connected"
	})
	second := app.activeSessionTab()
	view := ui.NewTester(app.View, 960, 640)
	app.runUI(func() {
		app.focusTerminalPane(first)
		app.toggleAIChat()
		first.conversation.remember("question A", "evidence A")
		app.aiChat.question = "unsent draft"
		app.aiChat.useTurn[0] = true
		app.focusTerminalPane(second)
	})
	view.Frame()
	if d := app.aiChat; d == nil || d.pane != second || d.question != "" || d.useTurn[0] || len(second.conversation.turns) != 0 || view.HasText("evidence A") {
		t.Fatal("first host's conversation leaked into the second")
	}
	second.conversation.remember("question B", "evidence B")
	for _, tc := range []struct {
		pane         *SessionTab
		own, foreign string
	}{{second, "evidence B", "evidence A"}, {first, "evidence A", "evidence B"}} {
		app.runUI(func() { app.focusTerminalPane(tc.pane) })
		view.Frame()
		if !view.HasText(tc.own) || view.HasText(tc.foreign) {
			t.Fatal("wrong host history displayed")
		}
		clickNavigation(t, view, "引用对话 1")
		clickNavigation(t, view, "输入问题")
		view.Type("continue")
		clickNavigation(t, view, "预览")
		if d := app.aiChat; d == nil || !strings.Contains(d.preview, tc.own) || strings.Contains(d.preview, tc.foreign) || strings.Contains(d.preview, "unsent draft") {
			t.Fatal("preview included evidence outside the selected host")
		}
	}
}

func TestChatReloadsV190SettingsAndLeavesWorkspaceUsableWhenDisabled(t *testing.T) {
	// Seed only the model, key and host limit from the v1.9.0 store format.
	server := newTestSSHServer(t, "fixture")
	previous, pane := connectedFixture(t, server)
	hostID := pane.host.ID
	cfg := enableTestAI(t, previous, "http://127.0.0.1:11434/v1")
	cfg.Hosts[hostID] = ai.LocalOnly
	if err := previous.store.SaveAISettings(t.Context(), previous.vault, cfg, []byte("original-key"), false); err != nil {
		t.Fatal(err)
	}
	previous.Shutdown()
	reopened, err := NewApp(Options{DataDir: previous.dataDir, SkipLoadVT: true, DialConn: server.dial})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Shutdown()
	reopened.unlockPass = "test-master-password"
	reopened.submitUnlock()
	loaded, err := reopened.store.AISettings(t.Context(), reopened.vault)
	if err != nil || !reopened.aiEnabled || loaded.Revision != cfg.Revision+1 || loaded.BaseURL != cfg.BaseURL ||
		loaded.Model != cfg.Model || loaded.Hosts[hostID] != ai.LocalOnly || reopened.aiChat != nil {
		t.Fatal("model settings changed on restart", err)
	}
	key, err := reopened.store.AIKey(t.Context(), reopened.vault, loaded)
	defer clear(key)
	if err != nil || !bytes.Equal(key, []byte("original-key")) {
		t.Fatal("saved credential not available", err)
	}
	reopened.runUI(func() { reopened.connectHost(hostID) })
	waitForDrawer(t, reopened, "original host", func() bool {
		return reopened.activeSessionTab() != nil && reopened.activeSessionTab().status == "connected"
	})
	current := reopened.activeSessionTab()
	reopened.runUI(reopened.toggleAIChat)
	if reopened.aiChat == nil || reopened.aiChat.settings.Revision != loaded.Revision {
		t.Fatal("chat did not use the saved model settings")
	}
	reopened.runUI(func() {
		current.conversation.remember("question", "answer")
		reopened.openAISettings()
		reopened.aiSettings.settings.Policy = ai.Disabled
		reopened.saveAISettings(reopened.aiSettings)
		reopened.toggleAIChat()
	})
	if reopened.aiEnabled || reopened.aiSettings != nil || current.conversation != nil || reopened.aiChat != nil {
		t.Fatal("chat opened while disabled")
	}
	reopened.runUI(reopened.openSnippetPanel)
	if reopened.snippets == nil {
		t.Fatal("disabled AI blocked offline snippets")
	}
	reopened.runUI(func() {
		reopened.closeSnippetPanel()
		reopened.openTerminalPrefsModal()
	})
	if reopened.termPrefsModal == nil {
		t.Fatal("disabled AI blocked terminal preferences")
	}
}
