package sshproxy

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestJumpPoolReusesJumpAcrossFiveSessionsAndDrains(t *testing.T) {
	st, vault, target, _ := newTestStoreVaultHost(t, "fixture-password", false)
	targetServer := newMockSSHServer(t, "fixture-password", "")
	jumpServer := newMockSSHServer(t, "fixture-password", "")

	jump := *target
	jump.Name, jump.Address = "bastion-2fa", "bastion.example"
	var err error
	jump.ID, err = st.CreateHost(&jump)
	if err != nil {
		t.Fatal(err)
	}
	target.JumpIDs = []int64{jump.ID}
	if err := st.UpdateHost(target); err != nil {
		t.Fatal(err)
	}
	trustFixtureHost(t, st, &jump, jumpServer.hostPubKey)
	trustFixtureHost(t, st, target, targetServer.hostPubKey)

	jumpServer.forward = func(addr string) (net.Conn, error) {
		if addr != hostEndpoint(*target).String() {
			return nil, errors.New("unexpected forward target")
		}
		return targetServer.dial(context.Background(), addr)
	}

	var jumpDials atomic.Int32
	pool := NewJumpPool(80 * time.Millisecond)
	defer pool.DrainAll()

	cfg := BridgeConfig{
		Host:     target,
		Store:    st,
		Vault:    vault,
		JumpPool: pool,
		DialConn: func(_ context.Context, addr string) (net.Conn, error) {
			if addr != hostEndpoint(jump).String() {
				return nil, errors.New("expected jump endpoint")
			}
			jumpDials.Add(1)
			client, peer := newBufferedConnPair()
			go jumpServer.handleConn(peer)
			return client, nil
		},
	}

	// Open 5 sessions concurrently through the same jump host.
	const n = 5
	sessions := make([]*LiveSession, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		idx := i
		go func() {
			defer wg.Done()
			sessions[idx], errs[idx] = DialSession(context.Background(), cfg)
		}()
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("session %d dial failed: %v", i, err)
		}
		buf := make([]byte, len("STDOUT-HELLO\r\n"))
		if _, err := io.ReadFull(sessions[i], buf); err != nil {
			t.Fatalf("session %d read failed: %v", i, err)
		}
	}
	if got := jumpDials.Load(); got != 1 {
		t.Fatalf("expected exactly 1 jump dial for %d concurrent sessions, got %d", n, got)
	}
	if got := pool.ActiveCount(); got != 1 {
		t.Fatalf("expected 1 active pooled jump, got %d", got)
	}

	// Close 4 sessions; pooled jump must remain alive for the 5th and a 6th reuse.
	for i := 0; i < n-1; i++ {
		_ = sessions[i].Close()
	}
	s6, err := DialSession(context.Background(), cfg)
	if err != nil {
		t.Fatalf("6th session dial failed: %v", err)
	}
	if got := jumpDials.Load(); got != 1 {
		t.Fatalf("expected 6th session to reuse pooled jump, got %d dials", got)
	}
	_ = sessions[n-1].Close()
	_ = s6.Close()

	// Wait past idle grace (80ms) and verify automatic cleanup.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && pool.ActiveCount() > 0 {
		time.Sleep(15 * time.Millisecond)
	}
	if got := pool.ActiveCount(); got != 0 {
		t.Fatalf("expected idle pooled jump to expire, active=%d", got)
	}

	// Re-open, then verify DrainAll immediately zeroes pool count (LockVault semantics).
	s7, err := DialSession(context.Background(), cfg)
	if err != nil {
		t.Fatalf("7th session dial failed: %v", err)
	}
	if got := jumpDials.Load(); got != 2 {
		t.Fatalf("expected fresh jump dial after idle expiry, got %d", got)
	}
	pool.DrainAll()
	if got := pool.ActiveCount(); got != 0 {
		t.Fatalf("expected DrainAll to zero active pool count, got %d", got)
	}
	_ = s7.Close()
}

func TestJumpPoolEvictsBrokenConnection(t *testing.T) {
	st, vault, target, _ := newTestStoreVaultHost(t, "fixture-password", false)
	targetServer := newMockSSHServer(t, "fixture-password", "")
	jumpServer := newMockSSHServer(t, "fixture-password", "")

	jump := *target
	jump.Name, jump.Address = "bastion-drop", "drop.example"
	var err error
	jump.ID, err = st.CreateHost(&jump)
	if err != nil {
		t.Fatal(err)
	}
	target.JumpIDs = []int64{jump.ID}
	if err := st.UpdateHost(target); err != nil {
		t.Fatal(err)
	}
	trustFixtureHost(t, st, &jump, jumpServer.hostPubKey)
	trustFixtureHost(t, st, target, targetServer.hostPubKey)

	jumpServer.forward = func(addr string) (net.Conn, error) {
		return targetServer.dial(context.Background(), addr)
	}

	var peerMu sync.Mutex
	var lastPeer net.Conn
	var jumpDials atomic.Int32
	pool := NewJumpPool(5 * time.Second)
	defer pool.DrainAll()

	cfg := BridgeConfig{
		Host:     target,
		Store:    st,
		Vault:    vault,
		JumpPool: pool,
		DialConn: func(_ context.Context, _ string) (net.Conn, error) {
			jumpDials.Add(1)
			client, peer := newBufferedConnPair()
			peerMu.Lock()
			lastPeer = peer
			peerMu.Unlock()
			go jumpServer.handleConn(peer)
			return client, nil
		},
	}

	s1, err := DialSession(context.Background(), cfg)
	if err != nil {
		t.Fatalf("first dial: %v", err)
	}
	_ = s1.Close()
	if pool.ActiveCount() != 1 {
		t.Fatalf("expected 1 pooled entry, got %d", pool.ActiveCount())
	}

	// Simulate remote bastion disconnect.
	peerMu.Lock()
	_ = lastPeer.Close()
	peerMu.Unlock()

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && pool.ActiveCount() > 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if pool.ActiveCount() != 0 {
		t.Fatalf("broken pooled jump was not evicted")
	}

	s2, err := DialSession(context.Background(), cfg)
	if err != nil {
		t.Fatalf("redial after eviction failed: %v", err)
	}
	defer s2.Close()
	if got := jumpDials.Load(); got != 2 {
		t.Fatalf("expected fresh dial after eviction, got %d", got)
	}
}
