//go:build !windows

package sshproxy

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"ssh-guard/internal/store"
)

// This opt-in test sends a real signature request to the user's local Agent.
// The SSH server and all vault data remain local to the test.
func TestRealFIDO2AgentTouchAndCancellation(t *testing.T) {
	if os.Getenv("SSH_GUARD_FIDO2_REAL") != "1" {
		t.Skip("set SSH_GUARD_FIDO2_REAL=1 for interactive hardware verification")
	}
	socket := os.Getenv("SSH_AUTH_SOCK")
	if socket == "" {
		t.Fatal("SSH_AUTH_SOCK is not set")
	}
	conn, err := net.DialTimeout("unix", socket, 5*time.Second)
	if err != nil {
		t.Fatalf("connect Agent: %v", err)
	}
	keys, err := agent.NewClient(conn).List()
	conn.Close()
	if err != nil {
		t.Fatalf("list Agent identities: %v", err)
	}
	var identity ssh.PublicKey
	for _, item := range keys {
		switch item.Type() {
		case ssh.KeyAlgoSKED25519, ssh.KeyAlgoSKECDSA256:
			identity, err = ssh.ParsePublicKey(item.Marshal())
			if err != nil {
				t.Fatal(err)
			}
		}
		if identity != nil {
			break
		}
	}
	if identity == nil {
		t.Fatal("Agent has no OpenSSH FIDO2 identity; load a security-key identity with ssh-add")
	}
	t.Logf("testing Agent identity type %s; no public key material is logged", identity.Type())
	st, vault, host, _ := newTestStoreVaultHost(t, "unused", false)
	host.AuthType, host.AgentProvider = store.AuthAgent, store.AgentOpenSSH
	server := newMockSSHServer(t, "", "")
	server.cfg.PasswordCallback = nil
	server.cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if !bytes.Equal(key.Marshal(), identity.Marshal()) {
			return nil, errors.New("not the selected hardware identity")
		}
		return &ssh.Permissions{}, nil
	}
	trustFixtureHost(t, st, host, server.hostPubKey)
	cfg := BridgeConfig{Store: st, Vault: vault, Host: host, DialConn: server.dial}
	statuses := make(chan bool, 8)
	cfg.OnHardwareSign = func(_ string, waiting bool) { statuses <- waiting }
	t.Log("Touch or operate the security key when its indicator requests it; waiting up to two minutes")
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	client, err := connectSSHEndpoint(ctx, cfg, *host, server.dial)
	if err != nil {
		t.Fatalf("real hardware authentication: %v", err)
	}
	client.Close()
	select {
	case waiting := <-statuses:
		if !waiting {
			t.Fatal("missing hardware wait start")
		}
	default:
		t.Fatal("no hardware signing feedback")
	}
	select {
	case waiting := <-statuses:
		if waiting {
			t.Fatal("missing hardware wait end")
		}
	default:
		t.Fatal("hardware wait did not finish")
	}
	t.Log("For the cancellation test do not touch the security key")
	ctx2, cancel2 := context.WithCancel(t.Context())
	defer cancel2()
	done := make(chan error, 1)
	go func() {
		c, err := connectSSHEndpoint(ctx2, cfg, *host, server.dial)
		if c != nil {
			c.Close()
		}
		done <- err
	}()
	select {
	case waiting := <-statuses:
		if !waiting {
			t.Fatal("unexpected signing state")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("second signing request did not start")
	}
	cancel2()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled hardware request unexpectedly succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not close the Agent handshake")
	}
	select {
	case waiting := <-statuses:
		if waiting {
			t.Fatal("unexpected signing state after cancellation")
		}
	default:
		t.Fatal("cancellation did not clear the signing wait")
	}
}
