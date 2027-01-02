package sshproxy

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
)

// Observe independently which bytes reached the shell and which command the
// server received through an exec request. The fixture never invokes a shell.
type diagnosticServer struct {
	*mockSSHServer
	exec  chan string
	input chan []byte
	run   func(ssh.Channel)
}

func diagnosticFixture(t *testing.T) (BridgeConfig, *diagnosticServer) {
	t.Helper()
	st, vault, host, _ := newTestStoreVaultHost(t, "fixture", false)
	s := &diagnosticServer{mockSSHServer: newMockSSHServer(t, "fixture", ""), exec: make(chan string, 8), input: make(chan []byte, 1)}
	trustFixtureHost(t, st, host, s.hostPubKey)
	s.interceptSession = func(n ssh.NewChannel) bool {
		ch, requests, err := n.Accept()
		if err != nil {
			return true
		}
		go func() {
			defer ch.Close()
			for req := range requests {
				switch req.Type {
				case "pty-req", "window-change":
					_ = req.Reply(true, nil)
				case "shell":
					_ = req.Reply(true, nil)
					input, _ := io.ReadAll(ch)
					s.input <- input
					return
				case "exec":
					var payload struct{ Command string }
					if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
						t.Error(err)
						return
					}
					s.exec <- payload.Command
					_ = req.Reply(true, nil)
					if s.run != nil {
						s.run(ch)
					} else {
						_, _ = ch.Write([]byte("private-output"))
						_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
					}
					return
				default:
					_ = req.Reply(false, nil)
				}
			}
		}()
		return true
	}
	return BridgeConfig{Store: st, Vault: vault, Host: host, DialConn: s.dial}, s
}

func diagnosticApproval(id string) DiagnosticApproval {
	return DiagnosticApproval{TaskID: "task", OperationID: id, Step: 1, Attempt: 1, Version: 1,
		Expires: time.Now().Add(time.Minute), Validate: func(ctx context.Context) error { return ctx.Err() }}
}

func mustPrepareDiagnostic(t *testing.T, cfg BridgeConfig, check string) *ScriptPlan {
	t.Helper()
	p, err := PrepareDiagnostic(t.Context(), cfg.Store, cfg.Vault, *cfg.Host, check)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDiagnosticCatalogGuardAndSingleUse(t *testing.T) {
	cfg, server := diagnosticFixture(t)
	for check, cmd := range map[string]string{"disk": "LC_ALL=C /bin/df -Pk", "inode": "LC_ALL=C /bin/df -Pi", "kernel": "LC_ALL=C /bin/uname -r"} {
		if DiagnosticCommand(check) != cmd {
			t.Fatal("catalog changed", check)
		}
	}
	for _, check := range []string{"", "custom", "disk /tmp", "kernel\nuname"} {
		if _, err := PrepareDiagnostic(t.Context(), cfg.Store, cfg.Vault, *cfg.Host, check); !errors.Is(err, ErrDiagnosticUnavailable) || DiagnosticCommand(check) != "" {
			t.Fatal("accepted non-catalog command", check)
		}
	}
	for _, rule := range []store.GuardRule{
		{Name: "review", Pattern: "/bin/df", Action: "confirm"},
		{Name: "deny", Pattern: "-Pi$", Action: "block"},
	} {
		if err := cfg.Store.SaveGuardRule(t.Context(), cfg.Vault, rule); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := PrepareDiagnostic(t.Context(), cfg.Store, cfg.Vault, *cfg.Host, "inode"); !errors.Is(err, ErrSnippetBlocked) {
		t.Fatalf("manual guard off allowed a blocked check: %v", err)
	}
	live, err := DialSession(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	denied := mustPrepareDiagnostic(t, cfg, "disk").RunDiagnostic(t.Context(), cfg, live, diagnosticApproval("declined"))
	if denied.Status != "blocked" || denied.AuditError || len(server.exec) != 0 {
		t.Fatal("missing per-item confirmation was ignored", denied)
	}
	p := mustPrepareDiagnostic(t, cfg, "disk")
	if p.Confirmation() != "review" || p.Run(t.Context(), cfg, live, true).Err == nil {
		t.Fatal("ordinary script path bypassed diagnostic approval")
	}
	approval := diagnosticApproval("approved")
	approval.Confirmed = true
	results := make(chan DiagnosticResult, 2)
	for range 2 {
		go func() { results <- p.RunDiagnostic(t.Context(), cfg, live, approval) }()
	}
	a, b := <-results, <-results
	if a.Status == "invalid" {
		a, b = b, a
	}
	if a.Status != "success" || a.Output != "private-output" || a.AuditError || b.Status != "invalid" || len(server.exec) != 1 || <-server.exec != DiagnosticCommand("disk") {
		t.Fatalf("wrong single-use result: %+v, %+v", a, b)
	}
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case in := <-server.input:
		if len(in) != 0 {
			t.Fatal("diagnostic bytes reached the PTY")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("PTY did not close")
	}
	rows, err := cfg.Store.ListAuditLogs(20)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, row := range rows {
		if strings.Contains(row.Detail, "/bin/") || strings.Contains(row.Detail, "private-output") || strings.Contains(row.Detail, "fixture") {
			t.Fatalf("raw data in event %s", row.EventType)
		}
		if row.BatchID == approval.TaskID {
			counts[row.Result]++
		}
	}
	if counts["confirmed"] != 1 || counts["success"] != 1 || counts["blocked"] != 1 {
		t.Fatalf("diagnostic audit: %v", counts)
	}
}

func TestDiagnosticRevalidatesAuthorizationAndAudit(t *testing.T) {
	cfg, server := diagnosticFixture(t)
	if err := cfg.Store.SaveGuardRule(t.Context(), cfg.Vault, store.GuardRule{Name: "review", Pattern: "/bin/df", Action: "confirm"}); err != nil {
		t.Fatal(err)
	}
	live, err := DialSession(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	for _, tc := range []struct{ id, want string }{
		{"expired", "expired"}, {"revoked", "invalid"}, {"audit-error", "failed"}, {"stale-session", "invalid"},
	} {
		p := mustPrepareDiagnostic(t, cfg, "disk")
		approval := diagnosticApproval(tc.id)
		approval.Confirmed = true
		switch tc.id {
		case "expired":
			approval.Expires = time.Now().Add(-time.Second)
		case "revoked":
			approval.Validate = func(ctx context.Context) error {
				rows, err := cfg.Store.ListAuditLogs(10)
				if err != nil {
					return err
				}
				for _, row := range rows {
					if row.OperationID == tc.id+":guard" {
						return ErrDiagnosticInvalid
					}
				}
				return nil
			}
		case "audit-error":
			// Force the unique override insert to fail while the attempt is valid.
			if err := cfg.Store.RecordDiagnosticSkip(t.Context(), *cfg.Host, "other", tc.id+":guard", "disk", 1, 1, 1, "skipped"); err != nil {
				t.Fatal(err)
			}
		case "stale-session":
			_ = live.Close()
		}
		got := p.RunDiagnostic(t.Context(), cfg, live, approval)
		if got.Status != tc.want || got.AuditError != (tc.id == "audit-error") || len(server.exec) != 0 {
			t.Fatalf("%s: %+v, exec=%d", tc.id, got, len(server.exec))
		}
	}
}

func TestDiagnosticRouteChangesRejectBeforeDial(t *testing.T) {
	cfg, server := diagnosticFixture(t)
	var calls atomic.Int32
	cfg.DialConn = func(ctx context.Context, addr string) (net.Conn, error) { calls.Add(1); return server.dial(ctx, addr) }
	for _, mode := range []string{"ephemeral", "pty", "jumpserver"} {
		h := *cfg.Host
		switch mode {
		case "ephemeral":
			h.ID = 0
		case "pty":
			h.RouteMode = store.RoutePTYJump
		case "jumpserver":
			h.IsJumpServer = true
		}
		if _, err := PrepareDiagnostic(t.Context(), cfg.Store, cfg.Vault, h, "disk"); !errors.Is(err, ErrDiagnosticUnavailable) {
			t.Errorf("%s: %v", mode, err)
		}
	}
	writer := testCredentialWriter(t, cfg.Store, cfg.Vault)
	jump := *cfg.Host
	jump.Name, jump.Address = "jump", "gateway.example"
	var err error
	jump.ID, err = writer.CreateHost(&jump)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Host.JumpIDs = []int64{jump.ID}
	if err := writer.UpdateHost(cfg.Host); err != nil {
		t.Fatal(err)
	}
	trustFixtureHost(t, cfg.Store, cfg.Host, server.hostPubKey)
	if _, err := PrepareDiagnostic(t.Context(), cfg.Store, cfg.Vault, *cfg.Host, "disk"); !errors.Is(err, ErrDiagnosticUnavailable) {
		t.Fatal("untrusted jump accepted", err)
	}
	trustFixtureHost(t, cfg.Store, &jump, server.hostPubKey)
	p := mustPrepareDiagnostic(t, cfg, "disk")
	jump.Address = "changed.example"
	if err := writer.UpdateHost(&jump); err != nil {
		t.Fatal(err)
	}
	trustFixtureHost(t, cfg.Store, &jump, server.hostPubKey)
	if got := p.RunDiagnostic(t.Context(), cfg, nil, diagnosticApproval("jump")); got.Status != "invalid" || calls.Load() != 0 {
		t.Fatal("retargeted jump dialed", got)
	}
	p = mustPrepareDiagnostic(t, cfg, "disk")
	trustFixtureHost(t, cfg.Store, &jump, newMockSSHServer(t, "fixture", "").hostPubKey)
	if got := p.RunDiagnostic(t.Context(), cfg, nil, diagnosticApproval("key")); got.Status != "invalid" || calls.Load() != 0 {
		t.Fatal("changed fingerprint accepted", got)
	}
}

func TestDiagnosticRechecksAfterAuthentication(t *testing.T) {
	cfg, server := diagnosticFixture(t)
	cfg.Host.AuthType = store.AuthInteractive
	writer := testCredentialWriter(t, cfg.Store, cfg.Vault)
	if err := writer.UpdateHost(cfg.Host); err != nil {
		t.Fatal(err)
	}
	trustFixtureHost(t, cfg.Store, cfg.Host, server.hostPubKey)
	server.cfg.PasswordCallback = nil
	server.cfg.KeyboardInteractiveCallback = func(_ ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
		_, err := ask("ops", "", []string{"OTP"}, []bool{false})
		return nil, err
	}
	if err := cfg.Store.SaveHostLabel(store.GroupLabel, 0, "new-group"); err != nil {
		t.Fatal(err)
	}
	groups, err := cfg.Store.ListHostLabelsContext(t.Context(), store.GroupLabel)
	if err != nil || len(groups) != 1 {
		t.Fatal(err)
	}
	var prompts atomic.Int32
	cfg.OnChallenge = func(ctx context.Context, _ AuthChallenge) ([]string, error) {
		prompts.Add(1)
		if err := writer.UpdateHostLabels(ctx, []int64{cfg.Host.ID}, store.HostLabelChange{GroupID: &groups[0].ID}); err != nil {
			return nil, err
		}
		return []string{"fixture-code"}, nil
	}
	p := mustPrepareDiagnostic(t, cfg, "kernel")
	r := p.RunDiagnostic(t.Context(), cfg, nil, diagnosticApproval("moved"))
	if r.Status != "invalid" || prompts.Load() != 1 || len(server.exec) > 0 {
		t.Fatalf("approval survived a group change during authentication: %+v", r)
	}
}

func TestDiagnosticExpiresDuringChannelOpen(t *testing.T) {
	cfg, server := diagnosticFixture(t)
	intercept := server.interceptSession
	var first atomic.Bool
	opened := make(chan ssh.NewChannel, 1)
	server.interceptSession = func(ch ssh.NewChannel) bool {
		if first.CompareAndSwap(false, true) {
			return intercept(ch)
		}
		opened <- ch
		return true
	}
	live, err := DialSession(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	p := mustPrepareDiagnostic(t, cfg, "kernel")
	approval := diagnosticApproval("delayed-open")
	approval.Expires = time.Now().Add(350 * time.Millisecond)
	done := make(chan DiagnosticResult, 1)
	go func() { done <- p.RunDiagnostic(t.Context(), cfg, live, approval) }()
	var pending ssh.NewChannel
	select {
	case pending = <-opened:
	case <-time.After(3 * time.Second):
		t.Fatal("no execution channel")
	}
	select {
	case r := <-done:
		if r.Status != "expired" || r.AuditError {
			t.Fatalf("open after expiry: %+v", r)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("channel open outlived the approval")
	}
	ch, reqs, err := pending.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer ch.Close()
	select {
	case req := <-reqs:
		if req != nil {
			t.Fatalf("late channel opened a %s request", req.Type)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("late channel was not released")
	}
}

func TestDiagnosticTransportResults(t *testing.T) {
	for _, tc := range []struct {
		name   string
		code   uint32
		output string
		status string
	}{
		{"success", 0, strings.Repeat("x", 65537), "success"},
		{"missing", 127, "missing binary", "unavailable"},
		{"incompatible", 1, "df: illegal option -- P", "unavailable"},
		{"error", 1, "access denied", "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, server := diagnosticFixture(t)
			server.run = func(ch ssh.Channel) {
				_, _ = io.WriteString(ch, tc.output)
				_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{tc.code}))
			}
			p := mustPrepareDiagnostic(t, cfg, "disk")
			r := p.RunDiagnostic(t.Context(), cfg, nil, diagnosticApproval(tc.name))
			if r.Status != tc.status || r.AuditError || r.Truncated != (len(tc.output) > 64<<10) || len(r.Output) > 64<<10 || len(server.exec) != 1 {
				t.Fatalf("result status=%s error=%v audit=%v bytes=%d", r.Status, r.Err, r.AuditError, len(r.Output))
			}
		})
	}
}

func TestDiagnosticTransportUnknownOnStop(t *testing.T) {
	cfg, server := diagnosticFixture(t)
	finish := make(chan struct{})
	defer close(finish)
	server.run = func(ch ssh.Channel) { <-finish }
	p := mustPrepareDiagnostic(t, cfg, "kernel")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan DiagnosticResult, 1)
	go func() { result <- p.RunDiagnostic(ctx, cfg, nil, diagnosticApproval("stopped")) }()
	select {
	case <-server.exec:
	case <-time.After(3 * time.Second):
		t.Fatal("command never submitted")
	}
	cancel()
	select {
	case got := <-result:
		if got.Status != "unknown" || got.AuditError {
			t.Fatalf("unexpected cancellation result: %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stop waited for a remote result")
	}
}
