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
