package sshproxy

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"regexp"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"ssh-guard/internal/crypto"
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

func holdGuardAuditConnection(t *testing.T, st *store.Store, vault *crypto.Vault, host *store.Host) func() error {
	t.Helper()
	ctx := t.Context()
	key := bytes.Repeat([]byte{3}, 32)
	rec := &store.Recording{ID: "audit-test", HostID: host.ID, HostName: host.Name, FilePath: "fixture.cast.enc", StartedAt: time.Now()}
	if err := st.CreateEncryptedRecording(ctx, vault, rec, key); err != nil {
		t.Fatal(err)
	}
	saved, err := st.GetRecording(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	revision, err := vault.Revision()
	if err != nil {
		t.Fatal(err)
	}

	// Hold the store's only SQLite connection at a controlled publish step.
	held, release := make(chan struct{}), make(chan struct{})
	recoveryDone := make(chan error, 1)
	go func() {
		recoveryDone <- st.CompleteRecordingRecovery(ctx, vault, revision, *saved, 1, func() error {
			close(held)
			<-release
			return nil
		})
	}()
	select {
	case <-held:
	case err := <-recoveryDone:
		t.Fatalf("could not hold the SQLite connection: %v", err)
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("timed out waiting for the SQLite connection to be held")
	}
	finish := sync.OnceValue(func() error {
		close(release)
		return <-recoveryDone
	})
	t.Cleanup(func() { _ = finish() })
	return finish
}

func TestGuardConfirmationExpiresWhileAuditConnectionIsBusy(t *testing.T) {
	st, vault, host, _ := newTestStoreVaultHost(t, "test", true)
	releaseConnection := holdGuardAuditConnection(t, st, vault, host)

	stdin := &guardTestStdin{}
	command := "echo fixture"
	_, _ = stdin.WriteString(command)
	request := GuardConfirmation{ID: "approval", SessionID: "session", Command: command, Deadline: time.Now().Add(500 * time.Millisecond)}
	session := &LiveSession{
		sessionID:     request.SessionID,
		host:          host,
		store:         st,
		stdin:         stdin,
		transportDone: make(chan struct{}),
		guardPending:  &guardConfirmationPending{request: request, submission: '\n'},
	}
	resolved := make(chan error, 1)
	go func() { resolved <- session.ResolveGuardConfirmation(request.ID, true) }()
	select {
	case err := <-resolved:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("confirmation did not expire during the audit write: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("confirmation waited past the deadline for the audit connection")
	}
	if got := stdin.String(); got != command+"\x03" {
		t.Fatalf("expired command was not cleared: %q", got)
	}

	if err := releaseConnection(); err != nil {
		t.Fatal(err)
	}
	logs, err := st.ListAuditLogs(10)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range logs {
		if entry.OperationID == request.ID {
			t.Fatalf("expired approval was recorded as %q", entry.Result)
		}
	}
	if err := session.ResolveGuardConfirmation(request.ID, true); err == nil {
		t.Fatal("expired confirmation remained usable")
	}
}

type failingGuardStdin struct {
	sending, release, closed chan struct{}
}

func (s *failingGuardStdin) Write([]byte) (int, error) {
	close(s.sending)
	<-s.release
	return 0, io.ErrClosedPipe
}

func (s *failingGuardStdin) Close() error {
	close(s.closed)
	return nil
}

func TestGuardSendFailureAuditCompletesBeforeSessionClose(t *testing.T) {
	st, vault, host, _ := newTestStoreVaultHost(t, "test", true)
	stdin := &failingGuardStdin{sending: make(chan struct{}), release: make(chan struct{}), closed: make(chan struct{})}
	releaseSend := sync.OnceFunc(func() { close(stdin.release) })
	defer releaseSend()
	request := GuardConfirmation{ID: "approval", SessionID: "session", Command: "echo fixture", Deadline: time.Now().Add(10 * time.Second)}
	session := &LiveSession{
		sessionID:     request.SessionID,
		host:          host,
		store:         st,
		stdin:         stdin,
		out:           newMemStream(),
		done:          make(chan struct{}),
		transportDone: make(chan struct{}),
		guardPending:  &guardConfirmationPending{request: request, submission: '\n'},
	}
	resolved := make(chan error, 1)
	go func() { resolved <- session.ResolveGuardConfirmation(request.ID, true) }()
	select {
	case <-stdin.sending:
	case err := <-resolved:
		t.Fatalf("command never reached the writer: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("command writer was not called")
	}

	releaseConnection := holdGuardAuditConnection(t, st, vault, host)
	go session.Close()
	select {
	case <-session.transportDone:
	case <-time.After(5 * time.Second):
		t.Fatal("session did not start closing")
	}
	releaseSend()
	select {
	case <-stdin.closed:
		t.Fatal("session closed before the send failure could be audited")
	case <-time.After(100 * time.Millisecond):
	}
	if err := releaseConnection(); err != nil {
		t.Fatal(err)
	}
	if err := <-resolved; !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("send failure was not returned: %v", err)
	}
	select {
	case <-session.done:
	case <-time.After(5 * time.Second):
		t.Fatal("session did not finish closing")
	}
	logs, err := st.ListAuditLogs(10)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range logs {
		if entry.OperationID == request.ID && entry.Result == "send_failed" {
			return
		}
	}
	t.Fatal("send failure audit outcome was not persisted")
}
