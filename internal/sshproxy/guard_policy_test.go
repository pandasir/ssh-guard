package sshproxy

import (
	"bytes"
	"context"
	"encoding/base64"
	"regexp"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"ssh-guard/internal/store"
)

type guardTestStdin struct{ bytes.Buffer }

func (s *guardTestStdin) Close() error { return nil }

func TestGuardPolicyPrioritizesHardBlockAndExceptions(t *testing.T) {
	p := &guardPolicy{builtin: make(map[string]guardRule), exempt: map[string]bool{}}
	for _, rule := range BuiltinGuardRules {
		p.builtin[rule.Name] = guardRule{id: rule.ID, name: rule.Name, action: "confirm"}
	}
	p.custom = []guardRule{{id: "custom:1", name: "custom", action: "block", pattern: regexp.MustCompile(`rm`)}}
	g := NewCommandGuard(true)
	g.policy = p
	result := g.Feed([]byte("echo ok\nrm -rf /\nignored\n"))
	if !result.Blocked || result.Confirm || result.Rule != "custom" || result.Forward != len("echo ok\n") || len(result.RuleIDs) != 2 {
		t.Fatalf("priority: %+v", result)
	}
	p.exempt["custom:1"] = true
	result = g.Feed([]byte("rm -rf /\nignored\n"))
	if !result.Blocked || !result.Confirm || result.Forward != len("rm -rf /") || result.Submission != '\n' {
		t.Fatalf("confirmation: %+v", result)
	}
	p.exempt["rm-critical"] = true
	result = g.Feed([]byte("rm -rf /\n"))
	if result.Blocked {
		t.Fatalf("exception: %+v", result)
	}
}

func TestGuardPolicyFindsMultipleBuiltinsInSingleCommand(t *testing.T) {
	p := &guardPolicy{builtin: make(map[string]guardRule), exempt: map[string]bool{"device-write": true}}
	for _, rule := range BuiltinGuardRules {
		p.builtin[rule.Name] = guardRule{id: rule.ID, name: rule.Name, action: "block"}
	}
	matches, _ := p.match("rm -rf / > /dev/sda", false)
	if len(matches) != 1 || matches[0].id != "rm-critical" {
		t.Fatalf("matches: %+v", matches)
	}
}

func TestGuardPolicyIsSnapshotPerConnection(t *testing.T) {
	st, vault, host, _ := newTestStoreVaultHost(t, "test", true)
	ctx := context.Background()
	if err := st.SaveGuardRule(ctx, vault, store.GuardRule{Name: "test", Action: "block", Pattern: "danger"}); err != nil {
		t.Fatal(err)
	}
	first, err := loadGuardPolicy(ctx, st, vault, host.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetGuardException(ctx, vault, host.ID, "custom:1", true); err != nil {
		t.Fatal(err)
	}
	second, err := loadGuardPolicy(ctx, st, vault, host.ID)
	if err != nil {
		t.Fatal(err)
	}
	if matches, _ := first.match("danger", false); len(matches) != 1 {
		t.Fatal("existing policy changed")
	}
	if matches, _ := second.match("danger", false); len(matches) != 0 {
		t.Fatal("new policy ignored exception")
	}
}

func TestGuardConfirmationSendsOnlyApprovedSubmission(t *testing.T) {
	st, vault, host, _ := newTestStoreVaultHost(t, "test", true)
	if err := st.SaveGuardRule(context.Background(), vault, store.GuardRule{Name: "custom", Action: "confirm", Pattern: "danger"}); err != nil {
		t.Fatal(err)
	}
	policy, err := loadGuardPolicy(context.Background(), st, vault, host.ID)
	if err != nil {
		t.Fatal(err)
	}
	stdin := &guardTestStdin{}
	requests := make(chan GuardConfirmation, 1)
	s := &LiveSession{sessionID: "fixture", host: host, store: st, stdin: stdin, guard: NewCommandGuard(true), out: newMemStream(), done: make(chan struct{}), transportDone: make(chan struct{}), onGuardConfirm: func(r GuardConfirmation) { requests <- r }}
	s.guard.policy = policy
	s.guardActive.Store(true)
	if _, err := s.Write([]byte("echo ok\ndanger\nignored\n")); err != nil {
		t.Fatal(err)
	}
	request := <-requests
	if got := stdin.String(); got != "echo ok\ndanger" {
		t.Fatalf("premature or missing input: %q", got)
	}
	if _, err := s.Write([]byte("unexpected\n")); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveGuardConfirmation(request.ID, true); err != nil {
		t.Fatal(err)
	}
	if got := stdin.String(); got != "echo ok\ndanger\n" {
		t.Fatalf("approved input: %q", got)
	}
	if err := s.ResolveGuardConfirmation(request.ID, true); err == nil {
		t.Fatal("approval reused")
	}
	logs, err := st.ListAuditLogs(20)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range logs {
		if entry.EventType == "OVERRIDE_CMD" {
			found = true
		}
	}
	if !found {
		t.Fatal("override audit missing")
	}
	if _, err := s.Write([]byte("danger\n")); err != nil {
		t.Fatal(err)
	}
	request = <-requests
	if err := s.ResolveGuardConfirmation(request.ID, false); err != nil {
		t.Fatal(err)
	}
	if got := stdin.String(); got != "echo ok\ndanger\ndanger\x03" {
		t.Fatalf("cancel did not clear line: %q", got)
	}
}

func TestGuardConfirmationFailsClosedOnAuditError(t *testing.T) {
	st, vault, host, _ := newTestStoreVaultHost(t, "test", true)
	if err := st.SaveGuardRule(context.Background(), vault, store.GuardRule{Name: "rule", Action: "confirm", Pattern: "danger"}); err != nil {
		t.Fatal(err)
	}
	policy, err := loadGuardPolicy(context.Background(), st, vault, host.ID)
	if err != nil {
		t.Fatal(err)
	}
	stdin := &guardTestStdin{}
	requests := make(chan GuardConfirmation, 1)
	s := &LiveSession{sessionID: "fixture", host: host, store: st, stdin: stdin, guard: NewCommandGuard(true), out: newMemStream(), done: make(chan struct{}), transportDone: make(chan struct{}), onGuardConfirm: func(r GuardConfirmation) { requests <- r }}
	s.guard.policy = policy
	s.guardActive.Store(true)
	if _, err := s.Write([]byte("danger\n")); err != nil {
		t.Fatal(err)
	}
	request := <-requests
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveGuardConfirmation(request.ID, true); err == nil {
		t.Fatal("audit failure allowed execution")
	}
	if stdin.String() != "danger\x03" {
		t.Fatalf("unsafe input: %q", stdin.String())
	}
	if err := s.ResolveGuardConfirmation(request.ID, true); err == nil {
		t.Fatal("request remained valid")
	}
}

func TestGuardConfirmationOverSSHPTY(t *testing.T) {
	server := newMockSSHServer(t, "test", "")
	st, vault, host, _ := newTestStoreVaultHost(t, "test", true)
	if err := st.UpsertKnownHost(&store.KnownHost{HostID: host.ID, KeyType: server.hostPubKey.Type(), Fingerprint: ssh.FingerprintSHA256(server.hostPubKey), PublicKeyBase64: base64.StdEncoding.EncodeToString(server.hostPubKey.Marshal())}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveGuardRule(context.Background(), vault, store.GuardRule{Name: "confirm", Action: "confirm", Pattern: "danger"}); err != nil {
		t.Fatal(err)
	}
	requests := make(chan GuardConfirmation, 1)
	live, err := DialSession(context.Background(), BridgeConfig{Store: st, Vault: vault, Host: host, DialConn: server.dial, OnGuardConfirm: func(r GuardConfirmation) { requests <- r }})
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if _, err := live.Write([]byte("echo ok\ndang")); err != nil {
		t.Fatal(err)
	}
	if _, err := live.Write([]byte("er\nignored\n")); err != nil {
		t.Fatal(err)
	}
	request := <-requests
	if err := live.ResolveGuardConfirmation(request.ID, true); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		server.mu.Lock()
		received := string(server.receivedIn)
		server.mu.Unlock()
		if received == "echo ok\ndanger\n" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	server.mu.Lock()
	received := string(server.receivedIn)
	server.mu.Unlock()
	t.Fatalf("unexpected PTY input: %q", received)
}

func TestGuardConfirmationExpiresAndRejectsStaleDecisions(t *testing.T) {
	st, vault, host, _ := newTestStoreVaultHost(t, "test", true)
	if err := st.SaveGuardRule(context.Background(), vault, store.GuardRule{Name: "test", Action: "confirm", Pattern: "danger"}); err != nil {
		t.Fatal(err)
	}
	policy, err := loadGuardPolicy(context.Background(), st, vault, host.ID)
	if err != nil {
		t.Fatal(err)
	}
	stdin := &guardTestStdin{}
	requests := make(chan GuardConfirmation, 1)
	s := &LiveSession{sessionID: "session", host: host, store: st, stdin: stdin, guard: NewCommandGuard(true), out: newMemStream(), done: make(chan struct{}), transportDone: make(chan struct{}), onGuardConfirm: func(r GuardConfirmation) { requests <- r }}
	s.guard.policy = policy
	s.guardActive.Store(true)
	if _, err := s.Write([]byte("danger\n")); err != nil {
		t.Fatal(err)
	}
	request := <-requests
	s.writeMu.Lock()
	s.guardPending.request.Deadline = time.Now().Add(-time.Second)
	s.writeMu.Unlock()
	if err := s.ResolveGuardConfirmation(request.ID, true); err != nil {
		t.Fatal(err)
	}
	if stdin.String() != "danger\x03" {
		t.Fatalf("expired submission escaped: %q", stdin.String())
	}
	if err := s.ResolveGuardConfirmation(request.ID, true); err == nil {
		t.Fatal("stale approval accepted")
	}
}
