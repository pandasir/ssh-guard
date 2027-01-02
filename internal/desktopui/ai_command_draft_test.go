package desktopui

import (
	"strings"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

func TestAICommandDraftOverSSH(t *testing.T) {
	server := newTestSSHServer(t, "fixture")
	opened := make(chan ssh.Channel, 1)
	input := make(chan string, 16)
	server.shellHandler = func(ch ssh.Channel) {
		opened <- ch
		defer close(input)
		buf := make([]byte, 4096)
		for {
			n, err := ch.Read(buf)
			if n > 0 {
				input <- string(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}
	app, pane := connectedFixture(t, server)
	live := pane.conn.liveSession()
	var serverPTY ssh.Channel
	select {
	case serverPTY = <-opened:
	case <-time.After(3 * time.Second):
		t.Fatal("SSH shell did not open")
	}
	output := func(text string) {
		t.Helper()
		if _, err := serverPTY.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	const command = "echo draft"
	assertUnavailable := func(reason string) {
		t.Helper()
		app.runUI(func() {
			if app.canStartAICommandDraft(pane, live) || app.startAICommandDraft(pane, live, command) {
				t.Errorf("draft enabled with %s", reason)
			}
		})
	}
	assertUnavailable("no prompt")
	output("\x1b]133;A\aops$ \x1b]133;B\a")
	waitForDrawer(t, app, "idle primary prompt", live.SnippetReady)
	output("\x1b[?1049h")
	waitForDrawer(t, app, "alternate screen", func() bool { return !live.SnippetReady() })
	assertUnavailable("alternate screen")
	output("\x1b[?1049l")
	waitForDrawer(t, app, "shell restored", live.SnippetReady)

	view := ui.NewTester(app.View, 960, 640)
	app.runUI(func() {
		for _, invalid := range []string{"", "echo invalid\n", "echo \x1b[31m", "echo ⟦HOST_1⟧", strings.Repeat("x", 16385)} {
			if app.startAICommandDraft(pane, live, invalid) {
				t.Fatal("invalid candidate started an operation")
			}
		}
		if !app.startAICommandDraft(pane, live, command) || pane.snippet == nil || !pane.snippet.ai {
			t.Fatal("AI draft did not start")
		}
	})
	waitForDrawer(t, app, "local draft", func() bool {
		text, ok := live.SnippetDraft()
		return ok && text == command+"│"
	})
	assertUnavailable("an active draft")
	view.Frame()
	if !view.Focused("Terminal") || !view.HasText("命令草稿") || strings.Contains(pane.term.Text(), command) {
		t.Fatal("draft missing from focused pane or leaked into scrollback")
	}
	view.Type("-edited")
	waitForDrawer(t, app, "local edits", func() bool {
		text, ok := live.SnippetDraft()
		return ok && text == command+"-edited│"
	})
	select {
	case got := <-input:
		t.Fatalf("before Enter, PTY received %q", got)
	case <-time.After(30 * time.Millisecond):
	}
	view.Key(0, ui.KeyEnter)
	select {
	case got := <-input:
		if got != command+"-edited\r" {
			t.Fatalf("on Enter, PTY received %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("manual Enter did not submit the draft")
	}
	output("\x1b]133;C\a\x1b]133;D;0\a\x1b]133;A\aops$ \x1b]133;B\a")
	waitForDrawer(t, app, "next prompt", live.SnippetReady)
	if _, err := live.Write([]byte("typed")); err != nil {
		t.Fatal(err)
	}
	assertUnavailable("existing input")
	select {
	case got := <-input:
		if got != "typed" {
			t.Fatalf("extra submission before manual input: %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("manual input did not reach the PTY")
	}
}

func TestAICommandDraftOnlyEnterSubmits(t *testing.T) {
	for _, mode := range []string{"plain", "bracketed"} {
		t.Run(mode, func(t *testing.T) {
			server := newTestSSHServer(t, "fixture")
			received := make(chan string, 1)
			server.shellHandler = func(ch ssh.Channel) {
				if mode == "bracketed" {
					_, _ = ch.Write([]byte("\x1b[?2004h"))
				}
				_, _ = ch.Write([]byte("\x1b]133;A\aops$ \x1b]133;B\a"))
				buf := make([]byte, 256)
				n, _ := ch.Read(buf)
				received <- string(buf[:n])
			}
			app, pane := connectedFixture(t, server)
			live := pane.conn.liveSession()
			waitForDrawer(t, app, "idle prompt", live.SnippetReady)
			app.runUI(func() {
				if !app.startAICommandDraft(pane, live, "echo draft") {
					t.Fatal("draft failed")
				}
			})
			waitForDrawer(t, app, "local draft", live.HasCommandDraft)
			view := ui.NewTester(app.View, 960, 640)
			view.Frame()
			view.Type("-typed")
			app.runUI(func() {
				for _, text := range []string{"-paste", "-suffix\r\n"} {
					if !app.handleTerminalPaste(pane.id, 0, transfer.TextData(text)) {
						t.Fatal("paste escaped draft")
					}
				}
				if app.pastePreview == nil || app.pastePreview.text != "-suffix" {
					t.Fatal("expected a single-line preview")
				}
				app.confirmPastePreview()
				if !app.handleTerminalPaste(pane.id, 0, transfer.TextData("one\ntwo")) || app.pastePreview != nil {
					t.Fatal("accepted multiple lines")
				}
			})
			const expected = "echo draft-typed-paste-suffix"
			waitForDrawer(t, app, "paste in input order", func() bool {
				text, ok := live.SnippetDraft()
				return ok && text == expected+"│"
			})
			_, _ = live.Write([]byte("\r"))
			if !live.HasCommandDraft() {
				t.Fatal("unattributed return submitted the draft")
			}
			view.Frame()
			view.Key(0, ui.KeyEnter)
			select {
			case got := <-received:
				if got != expected+"\r" {
					t.Fatalf("PTY received %q", got)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("Enter did not submit the draft")
			}
		})
	}
}

func TestAICommandDraftFollowsOriginalPane(t *testing.T) {
	server := newTestSSHServer(t, "fixture")
	server.snippetPrompt = true
	app, first := connectedFixture(t, server)
	original := first.conn.liveSession()
	waitForDrawer(t, app, "initial prompt", original.SnippetReady)
	const command = "echo pane-only"
	start := func(pane *SessionTab, live *sshproxy.LiveSession) {
		t.Helper()
		app.runUI(func() {
			if !app.startAICommandDraft(pane, live, command) {
				t.Fatal("ready pane rejected the draft")
			}
		})
		waitForDrawer(t, app, "active draft", func() bool {
			_, ok := live.SnippetDraft()
			return ok
		})
	}
	start(first, original)
	app.runUI(func() { app.splitTerminalPane(first, first.host.ID, false) })
	second := app.activeSessionTab()
	waitForDrawer(t, app, "second pane", func() bool {
		live := second.conn.liveSession()
		return second != first && second.status == "connected" && live != nil && live.SnippetReady() && original.SnippetReady()
	})
	live := second.conn.liveSession()
	app.runUI(func() {
		if first.snippet != nil || app.startAICommandDraft(first, original, command) || app.startAICommandDraft(second, original, command) {
			t.Fatal("same host allowed a draft to cross panes")
		}
		second.guardPrompt = &guardConfirmationDialog{open: true}
		if app.startAICommandDraft(second, live, command) {
			t.Fatal("draft started with a pending guard confirmation")
		}
		second.clearGuardPrompt()
		local := &SessionTab{kind: tabKindLocal, status: "connected"}
		localApp := &App{unlocked: true, tabs: []*SessionTab{local}}
		if localApp.startAICommandDraft(local, live, command) {
			t.Fatal("local terminal accepted an SSH draft")
		}
	})
	start(second, live)
	app.runUI(func() {
		app.toggleWorkspaceSyncInput()
		if !app.isSyncInputActive() || second.snippet != nil || app.startAICommandDraft(second, live, command) {
			t.Fatal("synchronized input retained or accepted an AI draft")
		}
		app.toggleWorkspaceSyncInput()
	})
	waitForDrawer(t, app, "cancelled draft released the prompt", live.SnippetReady)
	start(second, live)
	app.runUI(func() { app.reconnectTab(second) })
	waitForDrawer(t, app, "replacement session", func() bool {
		fresh := second.conn.liveSession()
		return second.status == "connected" && fresh != nil && fresh != live && fresh.SnippetReady()
	})
	fresh := second.conn.liveSession()
	app.runUI(func() {
		if second.snippet != nil || app.startAICommandDraft(second, live, command) ||
			strings.Contains(first.term.Text(), command) || strings.Contains(second.term.Text(), command) {
			t.Fatal("disconnected draft reached a different session")
		}
	})
	start(second, fresh)
	app.runUI(func() { app.LockVault("test") })
	if _, ok := fresh.SnippetDraft(); ok || second.snippet != nil {
		t.Fatal("vault lock retained the AI draft")
	}
}
