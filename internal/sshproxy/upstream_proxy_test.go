package sshproxy

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"ssh-guard/internal/store"
)

func TestUpstreamProxyKeepsSSHHostVerification(t *testing.T) {
	for _, kind := range []store.ProxyKind{store.ProxyHTTP, store.ProxySOCKS5} {
		t.Run(string(kind), func(t *testing.T) {
			st, vault, host, _ := newTestStoreVaultHost(t, "fixture", false)
			host.ProxyKind, host.ProxyAddress, host.Address = kind, "proxy.example:1080", "destination.example"
			if err := testCredentialWriter(t, st, vault).UpdateHost(host); err != nil {
				t.Fatal(err)
			}
			server := newMockSSHServer(t, "fixture", "")
			targets := make(chan string, 2)
			dial := func(_ context.Context, addr string) (net.Conn, error) {
				if addr != host.ProxyAddress {
					return nil, errors.New("proxy was bypassed")
				}
				conn, peer := newBufferedConnPair()
				go func() {
					defer peer.Close()
					if kind == store.ProxyHTTP {
						request, err := http.ReadRequest(bufio.NewReader(peer))
						if err != nil || request.Method != http.MethodConnect {
							return
						}
						targets <- request.Host
						io.WriteString(peer, "HTTP/1.1 200 Connection established\r\n\r\n")
					} else {
						var head [5]byte
						if _, err := io.ReadFull(peer, head[:3]); err != nil || head[0] != 5 || head[2] != 0 {
							return
						}
						peer.Write([]byte{5, 0})
						if _, err := io.ReadFull(peer, head[:]); err != nil || head[1] != 1 || head[3] != 3 {
							return
						}
						dest := make([]byte, int(head[4])+2)
						if _, err := io.ReadFull(peer, dest); err != nil {
							return
						}
						targets <- string(dest[:len(dest)-2])
						peer.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0})
					}
					server.handleConn(peer)
				}()
				return conn, nil
			}
			cfg := BridgeConfig{Host: host, Vault: vault, Store: st, DialConn: dial}
			var untrusted *HostKeyUntrustedError
			if _, err := DialSession(context.Background(), cfg); !errors.As(err, &untrusted) || untrusted.Endpoint.Address != host.Address {
				t.Fatalf("proxy hid SSH host key identity: %v", err)
			}
			trustFixtureHost(t, st, host, server.hostPubKey)
			live, err := DialSession(context.Background(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			live.Close()
			expected := host.Address
			if kind == store.ProxyHTTP {
				expected = hostEndpoint(*host).String()
			}
			for range 2 {
				if got := <-targets; got != expected {
					t.Fatalf("proxy received %q, want %q", got, expected)
				}
			}
		})
	}
}

func TestUpstreamProxyRejectsOrTimesOutWithoutFallback(t *testing.T) {
	for _, stall := range []bool{false, true} {
		dials := 0
		dial, err := upstreamTransport(store.ProxyHTTP, "proxy.example:8080", func(_ context.Context, addr string) (net.Conn, error) {
			dials++
			if addr != "proxy.example:8080" {
				t.Fatalf("proxy fallback dialed %q", addr)
			}
			c, peer := newBufferedConnPair()
			go func() {
				defer peer.Close()
				if _, err := http.ReadRequest(bufio.NewReader(peer)); err == nil && !stall {
					io.WriteString(peer, "HTTP/1.1 407 Proxy Authentication Required\r\n\r\n")
				} else {
					io.Copy(io.Discard, peer)
				}
			}()
			return c, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		_, err = dial(ctx, "destination.example:22")
		cancel()
		if dials != 1 || err == nil || (!stall && !strings.Contains(err.Error(), "407")) {
			t.Fatalf("proxy failed open: calls=%d, error=%v", dials, err)
		}
	}
}

func TestDirectModeDoesNotUseEnvironmentProxy(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://environment.example:8080")
	t.Setenv("ALL_PROXY", "socks5://environment.example:1080")
	st, vault, host, _ := newTestStoreVaultHost(t, "fixture", false)
	server := newMockSSHServer(t, "fixture", "")
	trustFixtureHost(t, st, host, server.hostPubKey)
	live, err := DialSession(context.Background(), BridgeConfig{Host: host, Store: st, Vault: vault, DialConn: func(ctx context.Context, addr string) (net.Conn, error) {
		if addr != hostEndpoint(*host).String() {
			t.Fatalf("direct path used environment proxy: %s", addr)
		}
		return server.dial(ctx, addr)
	}})
	if err != nil {
		t.Fatal(err)
	}
	live.Close()
}
