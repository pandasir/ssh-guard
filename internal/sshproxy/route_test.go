package sshproxy

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/store"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func TestTwoJumpSSHShellAndSFTPWithPerHopTrust(t *testing.T) {
	st, vault, target, _ := newTestStoreVaultHost(t, "fixture-password", false)
	targetServer := newMockSSHServer(t, "fixture-password", "")
	root := t.TempDir()
	targetServer.sftpHandler = func(ch ssh.Channel) {
		server, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(root))
		if err == nil {
			_ = server.Serve()
		}
	}
	createHop := func(name, addr string) *store.Host {
		t.Helper()
		hop := *target
		hop.Name, hop.Address = name, addr
		var err error
		hop.ID, err = testCredentialWriter(t, st, vault).CreateHost(&hop)
		if err != nil {
			t.Fatal(err)
		}
		return &hop
	}
	first, second := createHop("first", "first.example"), createHop("second", "second.example")
	target.JumpIDs = []int64{first.ID, second.ID}
	if err := testCredentialWriter(t, st, vault).UpdateHost(target); err != nil {
		t.Fatal(err)
	}
	jump1, jump2 := newMockSSHServer(t, "fixture-password", ""), newMockSSHServer(t, "fixture-password", "")
	heartbeats := make(chan string, 100)
	var stallSecond atomic.Bool
	for _, endpoint := range []struct {
		name    string
		fixture *mockSSHServer
	}{{first.Name, jump1}, {second.Name, jump2}, {target.Name, targetServer}} {
		endpoint.fixture.global = func(_ *ssh.ServerConn, requests <-chan *ssh.Request) {
			for req := range requests {
				if req.Type == "keepalive@openssh.com" {
					heartbeats <- endpoint.name
					if endpoint.name == second.Name && stallSecond.Load() {
						continue
					}
				}
				_ = req.Reply(false, nil)
			}
		}
	}
	var breakSecond atomic.Bool
	jump1.forward = func(addr string) (net.Conn, error) {
		if addr != hostEndpoint(*second).String() || breakSecond.Load() {
			return nil, errors.New("fixture hop unavailable")
		}
		return jump2.dial(context.Background(), addr)
	}
	jump2.forward = func(addr string) (net.Conn, error) {
		if addr != hostEndpoint(*target).String() {
			return nil, errors.New("wrong final host")
		}
		return targetServer.dial(context.Background(), addr)
	}
	firstFinished := make(chan struct{}, 10)
	heartbeatFailure := make(chan string, 1)
	dialCalls := 0
	cfg := BridgeConfig{Host: target, Store: st, Vault: vault, DialConn: func(_ context.Context, addr string) (net.Conn, error) {
		dialCalls++
		if addr != hostEndpoint(*first).String() {
			return nil, errors.New("unexpected direct TCP dial")
		}
		client, peer := newBufferedConnPair()
		go func() {
			jump1.handleConn(peer)
			firstFinished <- struct{}{}
		}()
		return client, nil
	}, OnStatus: func(status string) {
		if strings.Contains(status, "心跳失败") {
			heartbeatFailure <- status
		}
	}}
	for _, item := range []struct {
		host   *store.Host
		server *mockSSHServer
	}{{first, jump1}, {second, jump2}, {target, targetServer}} {
		_, err := DialSession(context.Background(), cfg)
		var unknown *HostKeyUntrustedError
		if !errors.As(err, &unknown) || unknown.Endpoint != hostEndpoint(*item.host) {
			t.Fatalf("expected trust prompt for %s, got %v", item.host.Name, err)
		}
		trustFixtureHost(t, st, item.host, item.server.hostPubKey)
		select {
		case <-firstFinished:
		case <-time.After(time.Second):
			t.Fatal("partial route wasn't closed")
		}
	}
	live, err := DialSession(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	output := make([]byte, len("STDOUT-HELLO\r\n"))
	if _, err := io.ReadFull(live, output); err != nil || string(output) != "STDOUT-HELLO\r\n" {
		t.Fatalf("final PTY output %q, %v", output, err)
	}
	if _, err := live.ListRemoteFiles(context.Background(), ""); err != nil {
		t.Fatalf("final SFTP: %v", err)
	}
	select {
	case <-heartbeats:
		t.Fatal("default route unexpectedly sent keepalive traffic")
	default:
	}
	live.startKeepAlive(20*time.Millisecond, cfg.OnStatus)
	seenHeartbeat := make(map[string]bool)
	wait := time.After(time.Second)
	for len(seenHeartbeat) < 3 {
		select {
		case name := <-heartbeats:
			seenHeartbeat[name] = true
		case <-wait:
			t.Fatalf("only received heartbeat on %+v", seenHeartbeat)
		}
	}
	stallSecond.Store(true)
	select {
	case msg := <-heartbeatFailure:
		if !strings.Contains(msg, second.Name) {
			t.Fatalf("wrong keepalive failure endpoint: %s", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("missed keepalives did not identify second hop")
	}
	select {
	case <-live.Done():
	case <-time.After(time.Second):
		t.Fatal("keepalive timeout did not close SSH session")
	}
	select {
	case <-firstFinished:
	case <-time.After(time.Second):
		t.Fatal("closing session retained first jump")
	}
	withProxy := *target
	withProxy.ProxyKind, withProxy.ProxyAddress = store.ProxyHTTP, "proxy.example:8080"
	proxied := cfg
	proxied.Host = &withProxy
	proxied.DialConn = func(_ context.Context, addr string) (net.Conn, error) {
		if addr != withProxy.ProxyAddress {
			return nil, errors.New("did not dial the selected proxy")
		}
		client, peer := newBufferedConnPair()
		go func() {
			defer peer.Close()
			request, err := http.ReadRequest(bufio.NewReader(peer))
			if err != nil || request.Host != hostEndpoint(*first).String() {
				return
			}
			io.WriteString(peer, "HTTP/1.1 200 Connection established\r\n\r\n")
			jump1.handleConn(peer)
		}()
		return client, nil
	}
	live, err = DialSession(context.Background(), proxied)
	if err != nil {
		t.Fatalf("proxy did not tunnel only the first hop: %v", err)
	}
	live.Close()
	if err := st.UpsertKnownHost(&store.KnownHost{HostID: second.ID, KeyType: "ssh-ed25519", Fingerprint: "old-key", PublicKeyBase64: "old-pub"}); err != nil {
		t.Fatal(err)
	}
	var mismatch *HostKeyMismatchError
	if _, err := DialSession(context.Background(), cfg); !errors.As(err, &mismatch) || mismatch.Endpoint.ID != second.ID {
		t.Fatalf("wanted second-hop mismatch, got %v", err)
	}
	logs, err := st.ListAuditLogs(10)
	if err != nil || len(logs) == 0 || logs[0].HostID != second.ID || logs[0].EventType != "MITM_ALERT" {
		t.Fatalf("audit did not identify second hop: %v, %+v", err, logs)
	}
	breakSecond.Store(true)
	if _, err := DialSession(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), "second") {
		t.Fatalf("broken tunnel did not identify failed hop: %v", err)
	}
	started := dialCalls
	second.JumpIDs = []int64{target.ID}
	if err := testCredentialWriter(t, st, vault).UpdateHost(second); err != nil {
		t.Fatal(err)
	}
	if _, err := DialSession(context.Background(), cfg); err == nil || dialCalls != started {
		t.Fatalf("cyclic route initiated network I/O: %v", err)
	}
}
