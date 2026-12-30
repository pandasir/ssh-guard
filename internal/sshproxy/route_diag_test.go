package sshproxy

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"path/filepath"
	"runtime"
	"testing"

	"golang.org/x/crypto/ssh/agent"
)

func TestAgentForwardingDefaultOffAndTOFUOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket agent fixture runs on unix")
	}

	// Start a local mock SSH agent on a temporary Unix domain socket.
	sockPath := filepath.Join(t.TempDir(), "agent.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Skipf("unix listen unavailable: %v", err)
	}
	defer ln.Close()
	t.Setenv("SSH_AUTH_SOCK", sockPath)

	keyring := agent.NewKeyring()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := keyring.Add(agent.AddedKey{PrivateKey: priv}); err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_ = agent.ServeAgent(keyring, conn)
			}(c)
		}
	}()

	st, vault, host, _ := newTestStoreVaultHost(t, "agent-pass", false)
	srv := newMockSSHServer(t, "agent-pass", "")

	// 1. Untrusted host with ForwardAgent=true MUST abort at TOFU and never request agent forwarding.
	host.ForwardAgent = true
	if err := testCredentialWriter(t, st, vault).UpdateHost(host); err != nil {
		t.Fatal(err)
	}
	if _, err := DialSession(context.Background(), BridgeConfig{
		Host:     host,
		Store:    st,
		Vault:    vault,
		DialConn: srv.dial,
	}); err == nil {
		t.Fatal("expected TOFU rejection on untrusted host")
	}
	srv.mu.Lock()
	untrustedReq := srv.agentFwdRequested
	srv.mu.Unlock()
	if untrustedReq {
		t.Fatal("agent forwarding was requested before TOFU verification")
	}

	// 2. Trusted host with ForwardAgent=false MUST NOT request agent forwarding.
	trustFixtureHost(t, st, host, srv.hostPubKey)
	host.ForwardAgent = false
	if err := testCredentialWriter(t, st, vault).UpdateHost(host); err != nil {
		t.Fatal(err)
	}
	s1, err := DialSession(context.Background(), BridgeConfig{
		Host:     host,
		Store:    st,
		Vault:    vault,
		DialConn: srv.dial,
	})
	if err != nil {
		t.Fatalf("dial with forward_agent=false failed: %v", err)
	}
	_ = s1.Close()
	srv.mu.Lock()
	defaultOffReq := srv.agentFwdRequested
	srv.mu.Unlock()
	if defaultOffReq {
		t.Fatal("agent forwarding was requested when forward_agent=false")
	}

	// 3. Trusted host with ForwardAgent=true attaches agent forwarding and writes AGENT_FWD audit log.
	host.ForwardAgent = true
	if err := testCredentialWriter(t, st, vault).UpdateHost(host); err != nil {
		t.Fatal(err)
	}
	s2, err := DialSession(context.Background(), BridgeConfig{
		Host:     host,
		Store:    st,
		Vault:    vault,
		DialConn: srv.dial,
	})
	if err != nil {
		t.Fatalf("dial with forward_agent=true failed: %v", err)
	}
	_ = s2.Close()
	srv.mu.Lock()
	optInReq := srv.agentFwdRequested
	srv.mu.Unlock()
	if !optInReq {
		t.Fatal("expected agent forwarding request on opted-in trusted host")
	}
	logs, err := st.ListAuditLogs(20)
	if err != nil {
		t.Fatal(err)
	}
	foundAudit := false
	for _, entry := range logs {
		if entry.EventType == "AGENT_FWD" && entry.HostID == host.ID {
			foundAudit = true
			break
		}
	}
	if !foundAudit {
		t.Fatalf("expected AGENT_FWD audit log entry, got %+v", logs)
	}
}

func TestDiagnoseRouteDetectsTCPForwardingDeniedAndHealthyChain(t *testing.T) {
	st, vault, target, _ := newTestStoreVaultHost(t, "diag-pass", false)
	jump := *target
	jump.Name, jump.Address = "bastion-no-fwd", "bastion.diag.example"
	var err error
	jump.ID, err = testCredentialWriter(t, st, vault).CreateHost(&jump)
	if err != nil {
		t.Fatal(err)
	}
	target.JumpIDs = []int64{jump.ID}
	if err := testCredentialWriter(t, st, vault).UpdateHost(target); err != nil {
		t.Fatal(err)
	}

	jumpSrv := newMockSSHServer(t, "diag-pass", "")
	targetSrv := newMockSSHServer(t, "diag-pass", "")
	trustFixtureHost(t, st, &jump, jumpSrv.hostPubKey)
	trustFixtureHost(t, st, target, targetSrv.hostPubKey)

	// Case 1: Bastion prohibits direct-tcpip -> TCPForwardingDenied == true.
	jumpSrv.rejectForwardProhibited = true
	res := DiagnoseRoute(context.Background(), BridgeConfig{
		Host:     target,
		Store:    st,
		Vault:    vault,
		DialConn: jumpSrv.dial,
	}, nil)
	if !res.TCPForwardingDenied || res.DeniedHopName != jump.Name {
		t.Fatalf("expected TCPForwardingDenied on %s, got %+v", jump.Name, res)
	}

	// Case 2: Bastion permits direct-tcpip -> full 2-hop chain passes.
	jumpSrv.rejectForwardProhibited = false
	jumpSrv.forward = func(addr string) (net.Conn, error) {
		if addr != hostEndpoint(*target).String() {
			return nil, errors.New("unexpected target")
		}
		return targetSrv.dial(context.Background(), addr)
	}
	okRes := DiagnoseRoute(context.Background(), BridgeConfig{
		Host:     target,
		Store:    st,
		Vault:    vault,
		DialConn: jumpSrv.dial,
	}, nil)
	if okRes.Err != nil || okRes.TCPForwardingDenied || len(okRes.Hops) != 2 {
		t.Fatalf("expected healthy 2-hop diag, got %+v", okRes)
	}
	if okRes.Hops[0].ForwardStatus != "ok" || okRes.Hops[1].TOFUStatus != "trusted" {
		t.Fatalf("unexpected hop statuses: %+v", okRes.Hops)
	}

	// Case 3: Pre-cancelled context aborts immediately.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	cancelRes := DiagnoseRoute(cctx, BridgeConfig{
		Host:     target,
		Store:    st,
		Vault:    vault,
		DialConn: jumpSrv.dial,
	}, nil)
	if !errors.Is(cancelRes.Err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %+v", cancelRes)
	}
}
