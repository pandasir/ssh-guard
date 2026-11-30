package sshproxy

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"testing"
	"time"

	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

func trustFixtureHost(t *testing.T, st *store.Store, host *store.Host, key ssh.PublicKey) {
	t.Helper()
	if err := st.UpsertKnownHost(&store.KnownHost{
		HostID: host.ID, Address: host.Address, Port: host.Port, KeyType: key.Type(),
		Fingerprint: ssh.FingerprintSHA256(key), PublicKeyBase64: base64.StdEncoding.EncodeToString(key.Marshal()),
	}); err != nil {
		t.Fatal(err)
	}
}

func TestLocalAgentSignsOnlyAfterTrustAndIsNeverForwarded(t *testing.T) {
	st, vault, host, _ := newTestStoreVaultHost(t, "unused", false)
	listener := configureAgentFixture(t, host)
	keyring := agent.NewKeyring()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := keyring.Add(agent.AddedKey{PrivateKey: private}); err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	server := newMockSSHServer(t, "", "")
	server.cfg.PasswordCallback = nil
	server.cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, pub ssh.PublicKey) (*ssh.Permissions, error) {
		if ssh.FingerprintSHA256(pub) != ssh.FingerprintSHA256(signer.PublicKey()) {
			return nil, errors.New("wrong agent identity")
		}
		return &ssh.Permissions{}, nil
	}
	forwarded := make(chan error, 1)
	server.onConnect = func(conn *ssh.ServerConn) {
		channel, _, err := conn.OpenChannel("auth-agent@openssh.com", nil)
		if err == nil {
			channel.Close()
		}
		forwarded <- err
	}
	served := make(chan error, 1)
	go func() {
		client, err := listener.Accept()
		if err == nil {
			defer client.Close()
			err = agent.ServeAgent(keyring, client)
		}
		served <- err
	}()
	cfg := BridgeConfig{Host: host, Store: st, Vault: vault, DialConn: server.dial}
	if _, err := DialSession(context.Background(), cfg); err == nil {
		t.Fatal("expected TOFU")
	}
	select {
	case <-served:
		t.Fatal("agent was opened before host-key trust")
	default:
	}
	trustFixtureHost(t, st, host, server.hostPubKey)
	live, err := DialSession(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	select {
	case <-served:
	case <-time.After(time.Second):
		t.Fatal("agent connection was retained after handshake")
	}
	select {
	case err := <-forwarded:
		if err == nil {
			t.Fatal("remote SSH server opened a forwarded agent channel")
		}
	case <-time.After(time.Second):
		t.Fatal("remote channel rejection did not complete")
	}
}

func TestCancelledHandshakeClosesStalledAgent(t *testing.T) {
	st, vault, host, _ := newTestStoreVaultHost(t, "unused", false)
	listener := configureAgentFixture(t, host)
	server := newMockSSHServer(t, "", "")
	server.cfg.PublicKeyCallback = func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
		return nil, errors.New("unexpected key")
	}
	trustFixtureHost(t, st, host, server.hostPubKey)
	agentStarted := make(chan struct{})
	agentStopped := make(chan struct{})
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		defer close(agentStopped)
		close(agentStarted)
		io.Copy(io.Discard, conn)
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := DialSession(ctx, BridgeConfig{Host: host, Store: st, Vault: vault, DialConn: server.dial})
		result <- err
	}()
	select {
	case <-agentStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("agent request did not start")
	}
	cancel()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("cancelled dial succeeded")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled handshake stalled")
	}
	select {
	case <-agentStopped:
	case <-time.After(time.Second):
		t.Fatal("stalled agent connection wasn't closed")
	}
}
