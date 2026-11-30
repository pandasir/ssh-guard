package sshproxy

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
	"golang.org/x/net/proxy"
)

func TestSessionForwardingTransfersAndCloses(t *testing.T) {
	st, vault, host, _ := newTestStoreVaultHost(t, "fixture", false)
	server := newMockSSHServer(t, "fixture", "")
	server.forward = func(addr string) (net.Conn, error) {
		if addr != "destination.example:2222" {
			return nil, errors.New("unexpected forwarding destination")
		}
		a, b := newBufferedConnPair()
		go func() { defer b.Close(); io.Copy(b, b) }()
		return a, nil
	}
	remoteIncoming := make(chan *ssh.ServerConn, 1)
	remoteCancelled := make(chan bool, 1)
	server.global = func(conn *ssh.ServerConn, requests <-chan *ssh.Request) {
		for req := range requests {
			var data struct {
				Addr string
				Port uint32
			}
			err := ssh.Unmarshal(req.Payload, &data)
			if req.Type == "tcpip-forward" && err == nil && data.Addr == "127.0.0.1" && data.Port == 0 {
				req.Reply(true, ssh.Marshal(struct{ Port uint32 }{20222}))
				remoteIncoming <- conn
			} else if req.Type == "cancel-tcpip-forward" {
				req.Reply(true, nil)
				remoteCancelled <- err == nil && data.Addr == "127.0.0.1" && data.Port == 20222
			} else {
				req.Reply(false, nil)
			}
		}
	}
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		if c, err := echo.Accept(); err == nil {
			defer c.Close()
			io.Copy(c, c)
		}
	}()
	trustFixtureHost(t, st, host, server.hostPubKey)
	live, err := DialSession(context.Background(), BridgeConfig{Host: host, Store: st, Vault: vault, DialConn: server.dial})
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	makeRule := func(id int64, kind store.ForwardKind, target string) store.ForwardRule {
		return store.ForwardRule{ID: id, HostID: host.ID, Kind: kind, Listen: "127.0.0.1:0", Target: target}
	}
	local := makeRule(1, store.ForwardLocal, "destination.example:2222")
	dynamic := makeRule(2, store.ForwardDynamic, "")
	remote := makeRule(3, store.ForwardRemote, echo.Addr().String())
	if _, active := live.ActiveForward(local.ID); active {
		t.Fatal("session auto-started forwarding")
	}
	localAddr, err := live.StartForward(local)
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.DialTimeout("tcp", localAddr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(time.Second))
	verifyForwardEcho(t, c)
	conflict := makeRule(4, store.ForwardLocal, local.Target)
	conflict.Listen = localAddr
	if _, err := live.StartForward(conflict); err == nil {
		t.Fatal("occupied address was accepted")
	}
	conflict.Listen = "0.0.0.0:0"
	if _, err := live.StartForward(conflict); err == nil {
		t.Fatal("non-loopback listener was accepted")
	}
	dynamicAddr, err := live.StartForward(dynamic)
	if err != nil {
		t.Fatal(err)
	}
	socks, err := proxy.SOCKS5("tcp", dynamicAddr, nil, &net.Dialer{Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	sc, err := socks.Dial("tcp", local.Target)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	sc.SetDeadline(time.Now().Add(time.Second))
	verifyForwardEcho(t, sc)
	rejected := makeRule(5, store.ForwardRemote, remote.Target)
	rejected.Listen = "127.0.0.1:9080"
	if _, err := live.StartForward(rejected); err == nil {
		t.Fatal("server-rejected remote listener was accepted")
	}
	if addr, err := live.StartForward(remote); err != nil || addr != "127.0.0.1:20222" {
		t.Fatalf("remote forward = %q, %v", addr, err)
	}
	serverConn := <-remoteIncoming
	channel, requests, err := serverConn.OpenChannel("forwarded-tcpip", ssh.Marshal(struct {
		Host   string
		Port   uint32
		Origin string
		From   uint32
	}{"127.0.0.1", 20222, "127.0.0.1", 12345}))
	if err != nil {
		t.Fatal(err)
	}
	defer channel.Close()
	go ssh.DiscardRequests(requests)
	verifyForwardEcho(t, channel)
	live.StopForward(remote.ID)
	if !<-remoteCancelled {
		t.Fatal("wrong remote listener was cancelled")
	}
	live.StopForward(local.ID)
	if _, err := c.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("rule stop retained its TCP connection: %v", err)
	}
	if _, active := live.ActiveForward(dynamic.ID); !active {
		t.Fatal("stopping one rule affected another")
	}
	serverConn.Close()
	select {
	case <-live.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("SSH disconnect did not close session")
	}
	if conn, err := net.DialTimeout("tcp", dynamicAddr, 250*time.Millisecond); err == nil {
		conn.Close()
		t.Fatal("SSH disconnect retained loopback listener")
	}
}

func verifyForwardEcho(t *testing.T, conn io.ReadWriter) {
	t.Helper()
	if _, err := io.WriteString(conn, "fixture"); err != nil {
		t.Fatal(err)
	}
	answer := make([]byte, len("fixture"))
	if _, err := io.ReadFull(conn, answer); err != nil || string(answer) != "fixture" {
		t.Fatalf("forwarded echo %q, %v", answer, err)
	}
}
