package sshproxy

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestConfiguredDirectKeepAliveAcceptsProtocolFailureReply(t *testing.T) {
	st, vault, host, _ := newTestStoreVaultHost(t, "fixture", false)
	host.KeepAliveSeconds = 1
	if err := testCredentialWriter(t, st, vault).UpdateHost(host); err != nil {
		t.Fatal(err)
	}
	var err error
	host, err = st.GetHost(host.ID)
	if err != nil {
		t.Fatal(err)
	}
	server := newMockSSHServer(t, "fixture", "")
	replied := make(chan struct{}, 5)
	server.global = func(_ *ssh.ServerConn, requests <-chan *ssh.Request) {
		for req := range requests {
			_ = req.Reply(false, nil)
			if req.Type == "keepalive@openssh.com" {
				replied <- struct{}{}
			}
		}
	}
	trustFixtureHost(t, st, host, server.hostPubKey)
	live, err := DialSession(context.Background(), BridgeConfig{Host: host, Store: st, Vault: vault, DialConn: server.dial})
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	for range 2 {
		select {
		case <-replied:
		case <-live.Done():
			t.Fatal("protocol rejection was treated like a dead connection")
		case <-time.After(2 * time.Second):
			t.Fatal("host setting did not start a heartbeat")
		}
	}
}

func TestKeepAliveDeduplicatesPooledJumpAndScopesEviction(t *testing.T) {
	st, vault, target, _ := newTestStoreVaultHost(t, "fixture", false)
	targetServer := newMockSSHServer(t, "fixture", "")
	jumpServer := newMockSSHServer(t, "fixture", "")

	var jumpProbes atomic.Int32
	jumpServer.global = func(_ *ssh.ServerConn, requests <-chan *ssh.Request) {
		for req := range requests {
			_ = req.Reply(false, nil)
			if req.Type == "keepalive@openssh.com" {
				jumpProbes.Add(1)
			}
		}
	}
	targetServer.global = func(_ *ssh.ServerConn, requests <-chan *ssh.Request) {
		for req := range requests {
			_ = req.Reply(false, nil)
		}
	}

	jump := *target
	jump.Name, jump.Address = "bastion-ka", "bastion-ka.example"
	var err error
	jump.ID, err = testCredentialWriter(t, st, vault).CreateHost(&jump)
	if err != nil {
		t.Fatal(err)
	}
	target.JumpIDs = []int64{jump.ID}
	target.KeepAliveSeconds = 1
	if err := testCredentialWriter(t, st, vault).UpdateHost(target); err != nil {
		t.Fatal(err)
	}
	trustFixtureHost(t, st, &jump, jumpServer.hostPubKey)
	trustFixtureHost(t, st, target, targetServer.hostPubKey)

	jumpServer.forward = func(addr string) (net.Conn, error) {
		return targetServer.dial(context.Background(), addr)
	}

	pool := NewJumpPool(5 * time.Second)
	defer pool.DrainAll()

	cfg := BridgeConfig{
		Host:     target,
		Store:    st,
		Vault:    vault,
		JumpPool: pool,
		DialConn: jumpServer.dial,
	}

	// Open 3 sessions sharing the same pooled jump host.
	s1, err := DialSession(context.Background(), cfg)
	if err != nil {
		t.Fatalf("dial s1: %v", err)
	}
	defer s1.Close()
	s2, err := DialSession(context.Background(), cfg)
	if err != nil {
		t.Fatalf("dial s2: %v", err)
	}
	defer s2.Close()
	s3, err := DialSession(context.Background(), cfg)
	if err != nil {
		t.Fatalf("dial s3: %v", err)
	}
	defer s3.Close()

	// Wait slightly over 1.5s: 1 deduplicated loop sends 1 probe (vs 3+ if duplicated).
	time.Sleep(1500 * time.Millisecond)
	if got := jumpProbes.Load(); got < 1 || got > 2 {
		t.Fatalf("expected deduplicated jump keepalive (1-2 probes in 1.5s across 3 sessions), got %d", got)
	}

	// Verify EvictKey evicts only the targeted route key and leaves sibling routes for the same HostID intact.
	siblingKey := JumpPoolKey{HostID: jump.ID, RouteHash: "sibling-route-hash"}
	cConn, sConn := newBufferedConnPair()
	go jumpServer.handleConn(sConn)
	cc, chans, reqs, err := ssh.NewClientConn(cConn, "sibling:22", &ssh.ClientConfig{
		User:            jump.Username,
		Auth:            []ssh.AuthMethod{ssh.Password("fixture")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		t.Fatalf("dial sibling: %v", err)
	}
	siblingClient := ssh.NewClient(cc, chans, reqs)
	_, relSibling, _, err := pool.Acquire(context.Background(), siblingKey, func(context.Context) (*ssh.Client, error) {
		return siblingClient, nil
	})
	if err != nil {
		t.Fatalf("acquire sibling: %v", err)
	}
	defer relSibling()

	if got := pool.ActiveCount(); got != 2 {
		t.Fatalf("expected 2 pooled entries for same jump host ID, got %d", got)
	}

	// Evict only s1's jump route key.
	pool.EvictKey(s1.routePoolKeys[0])
	if got := pool.ActiveCount(); got != 1 {
		t.Fatalf("expected EvictKey to preserve sibling route entry, active=%d", got)
	}
}
