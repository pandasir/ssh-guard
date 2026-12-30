package sshproxy

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"io"
	"net"
	"testing"
	"time"

	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
)

func TestLiveSessionCleanExitWithBufferedOutput(t *testing.T) {
	st, vault, host, _ := newTestStoreVaultHost(t, "fixture", false)
	server := newMockSSHServer(t, "fixture", "")
	trustFixtureHost(t, st, host, server.hostPubKey)
	transport := make(chan *ssh.ServerConn, 1)
	server.onConnect = func(conn *ssh.ServerConn) { transport <- conn }
	output := bytes.Repeat([]byte("X"), 90*1024)
	server.shellHandler = func(ch ssh.Channel) {
		conn := <-transport
		defer conn.Close()
		if _, err := ch.Write(output); err != nil {
			return
		}
		_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
		_ = ch.Close()
	}
	live, err := DialSession(t.Context(), BridgeConfig{Store: st, Vault: vault, Host: host, DialConn: server.dial})
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	// Hold back the reader until the transport is gone. The output exceeds the
	// stream's 64 KiB capacity so the stdout pump cannot have finished yet.
	select {
	case <-live.transportDone:
	case <-time.After(2 * time.Second):
		t.Fatal("transport cleanup waited for the terminal reader")
	}
	if got, err := io.ReadAll(live); err != nil || !bytes.Equal(got, output) {
		t.Fatalf("read %d of %d output bytes, err=%v", len(got), len(output), err)
	}
	<-live.Done()
	if live.UnexpectedDisconnect() {
		t.Fatal("successful exit followed by transport close was classified as a drop")
	}
}

func TestLiveSessionUnexpectedDisconnect(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	serverCfg := &ssh.ServerConfig{NoClientAuth: true}
	serverCfg.AddHostKey(signer)

	runTest := func(t *testing.T, abrupt bool) bool {
		t.Helper()
		st, vault, host, _ := newTestStoreVaultHost(t, "pw", false)
		if err := st.UpsertKnownHost(&store.KnownHost{
			HostID: host.ID, KeyType: signer.PublicKey().Type(),
			Fingerprint:     ssh.FingerprintSHA256(signer.PublicKey()),
			PublicKeyBase64: base64.StdEncoding.EncodeToString(signer.PublicKey().Marshal()),
		}); err != nil {
			t.Fatal(err)
		}

		cConn, sConn := newBufferedConnPair()
		go func() {
			defer sConn.Close()
			_, chans, reqs, err := ssh.NewServerConn(sConn, serverCfg)
			if err != nil {
				return
			}
			go ssh.DiscardRequests(reqs)
			for nc := range chans {
				ch, in, err := nc.Accept()
				if err != nil {
					continue
				}
				go func() {
					defer ch.Close()
					for req := range in {
						if req.WantReply {
							_ = req.Reply(true, nil)
						}
						if req.Type == "shell" {
							go func() {
								time.Sleep(30 * time.Millisecond)
								if abrupt {
									_ = sConn.Close()
								} else {
									_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
									_ = ch.Close()
								}
							}()
						}
					}
				}()
			}
		}()

		live, err := DialSession(context.Background(), BridgeConfig{
			Store: st, Vault: vault, Host: host, ClientIP: "test",
			DialConn: func(_ context.Context, _ string) (net.Conn, error) { return cConn, nil },
		})
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-live.Done():
		case <-time.After(3 * time.Second):
			_ = live.Close()
			t.Fatal("session did not end in time")
		}
		return live.UnexpectedDisconnect()
	}

	if got := runTest(t, false); got {
		t.Fatal("expected clean exit-status 0 to report UnexpectedDisconnect() == false")
	}
	if got := runTest(t, true); !got {
		t.Fatal("expected abrupt transport close to report UnexpectedDisconnect() == true")
	}
}
