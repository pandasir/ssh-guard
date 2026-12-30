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

	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
)

func TestJumpPoolReusesJumpAcrossFiveSessionsAndDrains(t *testing.T) {
	st, vault, target, _ := newTestStoreVaultHost(t, "fixture-password", false)
	targetServer := newMockSSHServer(t, "fixture-password", "")
	jumpServer := newMockSSHServer(t, "fixture-password", "")

	jump := *target
	jump.Name, jump.Address = "bastion-2fa", "bastion.example"
	var err error
	jump.ID, err = testCredentialWriter(t, st, vault).CreateHost(&jump)
	if err != nil {
		t.Fatal(err)
	}
	target.JumpIDs = []int64{jump.ID}
	if err := testCredentialWriter(t, st, vault).UpdateHost(target); err != nil {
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
	jump.ID, err = testCredentialWriter(t, st, vault).CreateHost(&jump)
	if err != nil {
		t.Fatal(err)
	}
	target.JumpIDs = []int64{jump.ID}
	if err := testCredentialWriter(t, st, vault).UpdateHost(target); err != nil {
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

func TestJumpPoolIsolatesDistinctUpstreamProxies(t *testing.T) {
	jump := store.Host{ID: 10, Name: "bastion", Address: "bastion.example", Port: 22, Username: "ops", AuthType: store.AuthPassword}
	hDirect := BuildJumpRouteHashWithProxy([]store.Host{jump}, "", "")
	hProxyA := BuildJumpRouteHashWithProxy([]store.Host{jump}, store.ProxyHTTP, "127.0.0.1:8080")
	hProxyB := BuildJumpRouteHashWithProxy([]store.Host{jump}, store.ProxyHTTP, "127.0.0.1:8081")
	hSocks := BuildJumpRouteHashWithProxy([]store.Host{jump}, store.ProxySOCKS5, "127.0.0.1:1080")
	if hDirect == hProxyA || hProxyA == hProxyB || hProxyA == hSocks || hDirect == hSocks {
		t.Fatalf("expected distinct route hashes across proxy configs: direct=%s proxyA=%s proxyB=%s socks=%s", hDirect, hProxyA, hProxyB, hSocks)
	}

	// End-to-end check: two targets sharing the same jump host but different proxies
	// must NOT reuse each other's pooled jump connection.
	st, vault, targetA, _ := newTestStoreVaultHost(t, "fixture-password", false)
	targetServer := newMockSSHServer(t, "fixture-password", "")
	jumpServer := newMockSSHServer(t, "fixture-password", "")

	jumpHost := *targetA
	jumpHost.Name, jumpHost.Address = "bastion-proxy-test", "bastion-proxy.example"
	var err error
	jumpHost.ID, err = testCredentialWriter(t, st, vault).CreateHost(&jumpHost)
	if err != nil {
		t.Fatal(err)
	}
	targetA.JumpIDs = []int64{jumpHost.ID}
	targetA.ProxyKind = store.ProxyHTTP
	targetA.ProxyAddress = "proxy-a.local:8080"
	if err := testCredentialWriter(t, st, vault).UpdateHost(targetA); err != nil {
		t.Fatal(err)
	}
	targetB := *targetA
	targetB.ID = 0
	targetB.Name = "target-b"
	targetB.ProxyKind = store.ProxyHTTP
	targetB.ProxyAddress = "proxy-b.local:8080"
	targetB.ID, err = testCredentialWriter(t, st, vault).CreateHost(&targetB)
	if err != nil {
		t.Fatal(err)
	}
	trustFixtureHost(t, st, &jumpHost, jumpServer.hostPubKey)
	trustFixtureHost(t, st, targetA, targetServer.hostPubKey)
	trustFixtureHost(t, st, &targetB, targetServer.hostPubKey)

	jumpServer.forward = func(addr string) (net.Conn, error) {
		return targetServer.dial(context.Background(), addr)
	}

	var dialedAddrsMu sync.Mutex
	var dialedAddrs []string
	dialHTTPProxy := func(_ context.Context, addr string) (net.Conn, error) {
		dialedAddrsMu.Lock()
		dialedAddrs = append(dialedAddrs, addr)
		dialedAddrsMu.Unlock()
		client, peer := newBufferedConnPair()
		go func() {
			// Minimal HTTP CONNECT responder then hand off to jumpServer.
			buf := make([]byte, 512)
			n, rerr := peer.Read(buf)
			if rerr != nil || n == 0 {
				_ = peer.Close()
				return
			}
			_, _ = peer.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
			jumpServer.handleConn(peer)
		}()
		return client, nil
	}

	pool := NewJumpPool(5 * time.Second)
	defer pool.DrainAll()

	sA, err := DialSession(context.Background(), BridgeConfig{
		Host: targetA, Store: st, Vault: vault, JumpPool: pool, DialConn: dialHTTPProxy,
	})
	if err != nil {
		t.Fatalf("dial targetA: %v", err)
	}
	defer sA.Close()

	sB, err := DialSession(context.Background(), BridgeConfig{
		Host: &targetB, Store: st, Vault: vault, JumpPool: pool, DialConn: dialHTTPProxy,
	})
	if err != nil {
		t.Fatalf("dial targetB: %v", err)
	}
	defer sB.Close()

	if got := pool.ActiveCount(); got != 2 {
		t.Fatalf("expected 2 isolated pooled jump entries for distinct proxies, got %d", got)
	}
	dialedAddrsMu.Lock()
	defer dialedAddrsMu.Unlock()
	if len(dialedAddrs) != 2 || dialedAddrs[0] != "proxy-a.local:8080" || dialedAddrs[1] != "proxy-b.local:8080" {
		t.Fatalf("expected separate dials to proxy-a and proxy-b, got %v", dialedAddrs)
	}
}

func TestJumpPoolCoalescedWaiterRetriesOnLeaderCancel(t *testing.T) {
	pool := NewJumpPool(5 * time.Second)
	defer pool.DrainAll()
	key := JumpPoolKey{HostID: 42, RouteHash: "coalesce-cancel"}

	server := newMockSSHServer(t, "pass", "")
	firstStarted := make(chan struct{})
	var dialCount atomic.Int32

	dialFn := func(ctx context.Context) (*ssh.Client, error) {
		attempt := dialCount.Add(1)
		if attempt == 1 {
			close(firstStarted)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		cConn, sConn := newBufferedConnPair()
		go server.handleConn(sConn)
		cfg := &ssh.ClientConfig{
			User:            "ops",
			Auth:            []ssh.AuthMethod{ssh.Password("pass")},
			HostKeyCallback: ssh.InsecureIgnoreHostKey(),
			Timeout:         5 * time.Second,
		}
		cc, chans, reqs, err := ssh.NewClientConn(cConn, "mock:22", cfg)
		if err != nil {
			_ = cConn.Close()
			return nil, err
		}
		return ssh.NewClient(cc, chans, reqs), nil
	}

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	leaderErr := make(chan error, 1)
	go func() {
		_, _, _, err := pool.Acquire(leaderCtx, key, dialFn)
		leaderErr <- err
	}()

	<-firstStarted

	waiterDone := make(chan error, 1)
	var waiterRelease func()
	go func() {
		_, rel, _, err := pool.Acquire(context.Background(), key, dialFn)
		waiterRelease = rel
		waiterDone <- err
	}()

	// Allow waiter to coalesce onto leader's inflight call, then cancel leader.
	time.Sleep(30 * time.Millisecond)
	cancelLeader()

	if err := <-leaderErr; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected leader context.Canceled, got %v", err)
	}
	select {
	case err := <-waiterDone:
		if err != nil {
			t.Fatalf("expected waiter to retry and succeed after leader cancel, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("waiter timed out after leader cancel")
	}
	if waiterRelease != nil {
		waiterRelease()
	}
	if got := dialCount.Load(); got != 2 {
		t.Fatalf("expected 2 dial attempts (1 canceled leader + 1 retried waiter), got %d", got)
	}
}
