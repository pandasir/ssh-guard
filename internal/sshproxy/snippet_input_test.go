package sshproxy

import (
	"context"
	"errors"
	"strings"
	"testing"

	"ssh-guard/internal/store"
)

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
	if err := s.ApplySnippet(t.Context(), []byte("ORIGINAL_EDITED"), true); err != nil {
		t.Fatal(err)
	}
	request = <-requests
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveGuardConfirmation(request.ID, true); err == nil || stdin.String() != "ORIGINAL_EDITED\r" {
		t.Fatal("audit write failure permitted a snippet")
	}
}
