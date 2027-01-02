package sshproxy

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
)

func TestCompleteCommandLine(t *testing.T) {
	for _, line := range []string{
		"echo 中文", "printf '%s' '|'", "echo \\|", "ls -la | head -n 20", "echo a > result", "echo hi # |",
	} {
		if !CompleteCommandLine(line) {
			t.Errorf("complete line rejected: %q", line)
		}
	}
	for _, line := range []string{
		"", "   ", "# comment", "echo a\nb", "echo \x1b[2J", "echo 'text", "echo \"text", "cat <<EOF",
		"echo $(date", "echo a |", "echo a |&", "ls &&", "cat ||", "echo >", "echo \\", "echo \ufffd",
	} {
		if CompleteCommandLine(line) {
			t.Errorf("unusable line accepted: %q", line)
		}
	}
}

func TestSnippetInputChecksTargetAndGuardEvenWithManualGuardOff(t *testing.T) {
	st, vault, host, _ := newTestStoreVaultHost(t, "fixture", false)
	for _, rule := range []store.GuardRule{
		{Name: "fixture block", Action: "block", Pattern: "^BLOCK_MARK$"},
		{Name: "fixture confirm", Action: "confirm", Pattern: "^ORIGINAL_EDITED$"},
	} {
		if err := st.SaveGuardRule(t.Context(), vault, rule); err != nil {
			t.Fatal(err)
		}
	}
	policy, err := loadGuardPolicy(t.Context(), st, vault, host.ID)
	if err != nil {
		t.Fatal(err)
	}
	stdin := &guardTestStdin{}
	requests := make(chan GuardConfirmation, 1)
	s := &LiveSession{
		sessionID: "snippet-fixture", host: host, store: st, stdin: stdin, guard: NewCommandGuard(false),
		out: newMemStream(), done: make(chan struct{}), transportDone: make(chan struct{}),
		onGuardConfirm: func(r GuardConfirmation) { requests <- r },
	}
	s.guard.policy = policy
	s.guardActive.Store(true)
	var observer terminalOSC
	observe := func(chunks ...string) {
		for _, chunk := range chunks {
			observer.feed([]byte(chunk), s.observeTerminalOSC)
		}
	}
	if err := s.ApplySnippet(t.Context(), []byte("ORIGINAL"), true); !errors.Is(err, ErrSnippetPrompt) {
		t.Fatalf("missing prompt: %v", err)
	}
	observe("\x1b]133;A\a", "\x1b]133;", "B\x1b", "\\")
	if !s.SnippetReady() {
		t.Fatal("split prompt marker did not arm the session")
	}
	s.ptyJumpMode = true
	if s.SnippetReady() || !errors.Is(s.ApplySnippet(t.Context(), []byte("ORIGINAL"), false), ErrSnippetPrompt) {
		t.Fatal("PTY jump prompt accepted a draft before reaching the target")
	}
	s.ptyTargetReady.Store(true)
	s.ptyManualTakeover.Store(true)
	if s.SnippetReady() {
		t.Fatal("unverified PTY takeover accepted a draft")
	}
	s.ptyManualTakeover.Store(false)
	if err := s.ApplySnippet(t.Context(), []byte("BLOCK_MARK"), true); !errors.Is(err, ErrSnippetBlocked) {
		t.Fatalf("snippet bypassed a hard block: %v", err)
	}
	if stdin.String() != "" {
		t.Fatal("blocked snippet reached the server")
	}
	if err := s.ApplySnippet(t.Context(), []byte("ORIGINAL"), false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write([]byte("_EDITED\r")); err != nil {
		t.Fatal(err)
	}
	request := <-requests
	if request.Command != "ORIGINAL_EDITED" || stdin.String() != "" {
		t.Fatal("edited draft was not guarded or was sent before approval")
	}
	if err := s.ResolveGuardConfirmation(request.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveGuardConfirmation(request.ID, true); err == nil || stdin.String() != "ORIGINAL_EDITED\r" {
		t.Fatalf("approval did not send the original command exactly once: %q", stdin.String())
	}
	logs, err := st.ListAuditLogs(20)
	if err != nil {
		t.Fatal(err)
	}
	var blockAudit, approvalAudit bool
	for _, row := range logs {
		blockAudit = blockAudit || row.EventType == "BLOCKED_CMD"
		approvalAudit = approvalAudit || row.EventType == "OVERRIDE_CMD"
		if strings.Contains(row.Detail, "ORIGINAL_EDITED") || strings.Contains(row.Detail, "BLOCK_MARK") {
			t.Fatal("plaintext snippet reached the audit log")
		}
	}
	if !blockAudit || !approvalAudit {
		t.Fatal("missing snippet guard audit")
	}

	observe("\x1b]133;C\a\x1b]133;D;0\a\x1b]133;A\a\x1b]133;B\a")
	bound, cancel := context.WithCancel(t.Context())
	if err := s.ApplySnippet(bound, []byte("ORIGINAL_EDITED"), true); err != nil {
		cancel()
		t.Fatal(err)
	}
	request = <-requests
	cancel()
	if err := s.ResolveGuardConfirmation(request.ID, true); err == nil || stdin.String() != "ORIGINAL_EDITED\r" {
		t.Fatal("cancelled request executed")
	}
	observe("\x1b]133;A\a\x1b]133;P;k=s\a\x1b]133;B\a")
	if s.SnippetReady() {
		t.Fatal("secondary prompt accepted a snippet")
	}
	observe("\x1b]133;A\a\x1b]133;B\a")
	s.guard.ObserveOutput([]byte("\x1b[?1049h"))
	if s.SnippetReady() {
		t.Fatal("alternate screen accepted a snippet")
	}
	s.guard.ObserveOutput([]byte("\x1b[?1049l"))
	observe("\x1b]133;A\a\x1b]133;B\a")
	if err := s.ApplySnippet(t.Context(), []byte("ORIGINAL"), false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write([]byte("_EDITED\r")); err != nil {
		t.Fatal(err)
	}
	request = <-requests
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveGuardConfirmation(request.ID, true); err == nil || stdin.String() != "ORIGINAL_EDITED\r" {
		t.Fatal("audit write failure permitted a snippet")
	}
	if err := s.ResolveGuardConfirmation(request.ID, true); err == nil || !s.SnippetReady() {
		t.Fatal("failed audit left a reusable confirmation or a stalled prompt")
	}
}

func TestCommandDraftExpiresWithPrompt(t *testing.T) {
	stdin := &guardTestStdin{}
	s := &LiveSession{stdin: stdin, guard: NewCommandGuard(true)}
	s.guardActive.Store(true)
	prompt := func() {
		s.observeTerminalOSC([]byte("133;A"))
		s.observeTerminalOSC([]byte("133;B"))
	}
	insert := func(command string) {
		t.Helper()
		revision, primary, ok := s.CompletionContext()
		if !ok || !primary {
			t.Fatal("primary prompt unavailable")
		}
		if err := s.ApplyCommandDraft(t.Context(), []byte(command), revision); err != nil {
			t.Fatal(err)
		}
	}
	for _, input := range []string{"x", "\r", "echo first\necho next", "\x1b[200~pasted\x1b[201~"} {
		prompt()
		insert("echo old")
		prompt()
		// The first write can arrive before the next UI frame notices the redraw.
		n, err := s.Write([]byte(input))
		if err != nil || n != len(input) || stdin.String() != input || s.HasCommandDraft() {
			t.Fatalf("first input %q reached PTY as %q: n=%d err=%v", input, stdin.String(), n, err)
		}
		stdin.Reset()
	}

	prompt()
	insert("echo stale")
	edit, enter := s.CommandDraftAction("-paste", false), s.CommandDraftAction("", true)
	if edit == nil || enter == nil {
		t.Fatal("active draft did not accept input")
	}
	// Neither the output pump nor the UI can wait on a blocked SSH write.
	s.writeMu.Lock()
	captured := make(chan bool, 1)
	go func() {
		prompt()
		captured <- s.HasCommandDraft() || s.CommandDraftAction("", true) != nil || s.CommandDraftAction("paste", false) != nil
	}()
	select {
	case stale := <-captured:
		s.writeMu.Unlock()
		if stale {
			t.Fatal("expired draft captured input for the new prompt")
		}
	case <-time.After(time.Second):
		s.writeMu.Unlock()
		t.Fatal("prompt redraw or input routing waited for a write")
	}
	if !s.SnippetReady() {
		t.Fatal("expired draft kept the new prompt busy")
	}
	insert("echo new")
	edit()
	enter()
	if text, ok := s.SnippetDraft(); !ok || text != "echo new│" || stdin.Len() != 0 {
		t.Fatal("queued stale input reached the new draft or the PTY")
	}
}

func TestSnippetDraftGuardOverSSH(t *testing.T) {
	st, vault, host, dir := newTestStoreVaultHost(t, "fixture", false)
	for _, rule := range []store.GuardRule{
		{Name: "stop", Action: "block", Pattern: "-blocked$"},
		{Name: "review", Action: "confirm", Pattern: "-review$"},
	} {
		if err := st.SaveGuardRule(t.Context(), vault, rule); err != nil {
			t.Fatal(err)
		}
	}
	server := newMockSSHServer(t, "fixture", "")
	trustFixtureHost(t, st, host, server.hostPubKey)
	const prompt = "\x1b]133;A\aops$ \x1b]133;B\a"
	received := make(chan string, 1)
	server.shellHandler = func(ch ssh.Channel) {
		_, _ = ch.Write([]byte(prompt))
		input, _ := io.ReadAll(ch)
		received <- string(input)
	}
	requests := make(chan GuardConfirmation, 1)
	live, err := DialSession(t.Context(), BridgeConfig{
		Store: st, Vault: vault, Host: host, RecordingsDir: dir, DialConn: server.dial,
		OnGuardConfirm: func(request GuardConfirmation) { requests <- request },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if _, err := io.ReadFull(live, make([]byte, len(prompt))); err != nil || !live.SnippetReady() {
		t.Fatalf("prompt unavailable: %v", err)
	}
	const command = "echo draft-private"
	if err := live.ApplySnippet(t.Context(), []byte(command+"-blocked"), false); !errors.Is(err, ErrSnippetBlocked) {
		t.Fatalf("preflight failed to block: %v", err)
	}
	editAndEnter := func(suffix string) {
		t.Helper()
		if err := live.ApplySnippet(t.Context(), []byte(command), false); err != nil {
			t.Fatal(err)
		}
		if _, err := live.Write([]byte(suffix + "\r")); err != nil {
			t.Fatal(err)
		}
	}
	editAndEnter("-blocked")
	requestApproval := func() GuardConfirmation {
		t.Helper()
		editAndEnter("-review")
		select {
		case req := <-requests:
			if !req.Snippet || req.Command != command+"-review" || req.SessionID != live.SessionID() {
				t.Fatal("confirmation was detached from the edited draft")
			}
			return req
		case <-time.After(3 * time.Second):
			t.Fatal("edited draft skipped confirmation")
			return GuardConfirmation{}
		}
	}

	expired := requestApproval()
	live.writeMu.Lock()
	live.guardPending.request.Deadline = time.Now().Add(-time.Second)
	live.writeMu.Unlock()
	if err := live.ResolveGuardConfirmation(expired.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := live.ResolveGuardConfirmation(expired.ID, true); err == nil {
		t.Fatal("expired approval was reusable")
	}
	stale := requestApproval()
	live.observeTerminalOSC([]byte("133;A"))
	live.observeTerminalOSC([]byte("133;B"))
	if live.SnippetReady() {
		t.Fatal("new prompt hid a pending approval")
	}
	if err := live.ResolveGuardConfirmation(stale.ID, true); !errors.Is(err, ErrSnippetPrompt) {
		t.Fatalf("old prompt approval: %v", err)
	}
	approved := requestApproval()
	if err := live.ResolveGuardConfirmation(approved.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := live.ResolveGuardConfirmation(approved.ID, true); err == nil {
		t.Fatal("second approval accepted")
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-received:
		if got != command+"-review\r" {
			t.Fatalf("PTY received %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server did not see EOF")
	}
	logs, err := st.ListAuditLogs(30)
	if err != nil {
		t.Fatal(err)
	}
	blocks, approvals := 0, 0
	for _, row := range logs {
		if strings.Contains(row.Detail, command) {
			t.Fatal("audit contains plaintext draft")
		}
		switch row.EventType {
		case "BLOCKED_CMD":
			blocks++
		case "OVERRIDE_CMD":
			approvals++
			if row.OperationID != approved.ID || row.SessionID != live.SessionID() || row.Result != "confirmed" {
				t.Fatal("approval audit mismatch")
			}
		}
	}
	if blocks != 2 || approvals != 1 {
		t.Fatalf("expected two blocks and one approval, got %d and %d", blocks, approvals)
	}
	recording, err := st.GetRecording(live.SessionID())
	if err != nil {
		t.Fatal(err)
	}
	reader, err := OpenRecordingReader(*recording, vault)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(readCastOutput(t, reader), command) {
		t.Fatal("draft leaked into the recording")
	}
}
