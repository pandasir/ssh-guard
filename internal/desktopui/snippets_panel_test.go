package desktopui

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

func TestSnippetWorkspaceAppliesOnlyToItsPane(t *testing.T) {
	app := newUnlockedTestApp(t)
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	server := newTestSSHServer(t, "fixture")
	server.snippetPrompt = true
	app.dialConnFn = server.dial
	ids := make(map[string]int64)
	for _, name := range []string{"scope-a", "scope-b"} {
		app.openAddHostModal()
		app.hostModal.name, app.hostModal.address = name, "127.0.0.1"
		app.hostModal.port, app.hostModal.username = "22", "ops"
		app.hostModal.authType, app.hostModal.password = store.AuthPassword, "fixture"
		app.saveHostForm()
		if app.hostOpen {
			t.Fatal(app.hostModal.errMsg)
		}
		for _, h := range app.hosts {
			if h.Name == name {
				ids[name] = h.ID
			}
		}
		if err := app.store.UpsertKnownHost(&store.KnownHost{
			HostID: ids[name], KeyType: server.pubKey.Type(), Fingerprint: ssh.FingerprintSHA256(server.pubKey),
			PublicKeyBase64: base64.StdEncoding.EncodeToString(server.pubKey.Marshal()),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := app.store.SaveSnippet(t.Context(), app.vault, store.Snippet{
			Title: "片段 " + name, Scope: store.SnippetHost, HostID: ids[name], Tags: []string{"check-" + name},
		}, []byte("echo "+name+"-command")); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.store.SaveGuardRule(t.Context(), app.vault, store.GuardRule{
		Name: "fixture confirmation", Action: "confirm", Pattern: "^echo fixture-confirm$",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.store.SaveSnippet(t.Context(), app.vault, store.Snippet{
		Title: "fixture-confirm", Scope: store.SnippetHost, HostID: ids["scope-a"],
	}, []byte("echo fixture-confirm")); err != nil {
		t.Fatal(err)
	}
	app.platform = "windows"
	app.uiMu.Lock()
	app.connectHost(ids["scope-a"])
	app.connectHost(ids["scope-b"])
	app.uiMu.Unlock()
	tester := ui.NewTester(app.View, 1280, 820)
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
		tester.Frame()
	}
	waitFor := func(what string, ready func() bool) {
		t.Helper()
		waitCond(t, 3*time.Second, func() bool {
			app.uiMu.Lock()
			defer app.uiMu.Unlock()
			return ready()
		}, what)
		tester.Frame()
	}
	waitFor("SSH prompt markers", func() bool {
		for _, pane := range app.tabs {
			if live := pane.conn.liveSession(); live == nil || !live.SnippetReady() {
				return false
			}
		}
		return true
	})
	first, second := app.tabs[0], app.tabs[1]
	tester.Key(ui.Ctrl|ui.Shift, ui.KeyP)
	tester.Frame()
	if app.snippets == nil || !tester.Focused("查找片段") || app.terminalShouldAutoFocus(second) {
		t.Fatal("snippet shortcut did not open and focus the panel")
	}
	tester.Type("scope-b")
	tester.Frame()
	if !tester.HasText("片段 scope-b") || tester.HasText("片段 scope-a") {
		t.Fatalf("scope search returned unexpected entries: %v", tester.Texts())
	}
	click("填入")
	waitFor("local snippet draft", func() bool {
		_, ok := second.conn.liveSession().SnippetDraft()
		return ok
	})
	if !tester.HasText("命令草稿") || strings.Contains(second.term.Text(), "scope-b-command") {
		t.Fatal("draft entered terminal scrollback before submission")
	}
	click("切换会话 scope-a")
	if _, ok := second.conn.liveSession().SnippetDraft(); ok || second.snippet != nil {
		t.Fatal("switch retained the original pane draft")
	}
	tester.Key(ui.Ctrl|ui.Shift, ui.KeyP)
	tester.Type("check-scope-a")
	tester.Frame()
	click("执行")
	waitFor("direct snippet reached only its pane", func() bool {
		return strings.Contains(first.term.Text(), "scope-a-command")
	})
	if strings.Contains(second.term.Text(), "scope-a-command") {
		t.Fatal("snippet executed in a different pane")
	}
	live := first.conn.liveSession()
	waitFor("shell ready again", live.SnippetReady)
	tester.Key(ui.Ctrl|ui.Shift, ui.KeyP)
	tester.Type("fixture-confirm")
	tester.Frame()
	click("执行")
	waitFor("snippet confirmation queued", func() bool {
		return first.guardPrompt != nil && first.guardPrompt.request.Snippet
	})
	requestID := first.guardPrompt.request.ID
	if !tester.HasText("确认执行命令") || strings.Contains(first.term.Text(), "fixture-confirm") {
		t.Fatal("snippet bypassed the session confirmation")
	}
	app.uiMu.Lock()
	app.LockVault("")
	app.uiMu.Unlock()
	if app.snippets != nil || first.snippet != nil || second.snippet != nil || first.guardPrompt != nil {
		t.Fatal("lock retained snippet state")
	}
	if err := live.ResolveGuardConfirmation(requestID, true); err == nil {
		t.Fatal("late confirmation survived the vault lock")
	}
}

func TestSnippetPalettePreviewKeyboardAndEmptyStates(t *testing.T) {
	app := newUnlockedTestApp(t)
	tester := ui.NewTester(app.View, 1100, 740)

	// Empty library distinguishes empty state from no-match state.
	app.openSnippetPanel()
	tester.Frame()
	if !tester.HasText("暂无命令片段，点击右上角「新建片段」添加") {
		t.Fatalf("expected empty library message, got %v", tester.Texts())
	}
	if !tester.HasText("当前无已连接的 SSH 窗格，仅支持管理片段。") {
		t.Fatalf("expected disconnected notice, got %v", tester.Texts())
	}

	// Open new snippet form and Esc returns to list without closing panel.
	if err := tester.Click("新建片段"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("标题 *") || !tester.HasText("命令 *") {
		t.Fatalf("expected field labels in snippet form, got %v", tester.Texts())
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if app.snippets == nil || app.snippets.form != nil {
		t.Fatal("Esc in form should return to snippet list rather than closing panel")
	}

	// Save two snippets and verify preview + Up/Down selection + search empty state.
	id1, err := app.store.SaveSnippet(t.Context(), app.vault, store.Snippet{Title: "alpha", Scope: store.SnippetGlobal}, []byte("uname -a"))
	if err != nil {
		t.Fatal(err)
	}
	id2, err := app.store.SaveSnippet(t.Context(), app.vault, store.Snippet{Title: "beta", Scope: store.SnippetGlobal}, []byte("df -h"))
	if err != nil {
		t.Fatal(err)
	}
	app.reloadSnippets(app.snippets)
	tester.Frame()
	if app.snippets.selectedID != id1 {
		t.Fatalf("expected first snippet selected, got %d", app.snippets.selectedID)
	}
	if err := tester.Click("预览"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("uname -a") {
		t.Fatalf("expected inline command preview uname -a, got %v", tester.Texts())
	}
	tester.Key(0, ui.KeyDown)
	tester.Frame()
	if app.snippets.selectedID != id2 || !tester.HasText("df -h") {
		t.Fatalf("KeyDown did not advance selection and preview: selected=%d texts=%v", app.snippets.selectedID, tester.Texts())
	}
	if err := tester.Click("查找片段"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	tester.Type("no-such-snippet")
	tester.Frame()
	if !tester.HasText("没有匹配的片段") {
		t.Fatalf("expected no-match message, got %v", tester.Texts())
	}
}
