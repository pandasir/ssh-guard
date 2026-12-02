package sshproxy

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"io"
	"reflect"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

type fakeHardwarePublicKey string

func (k fakeHardwarePublicKey) Type() string                        { return string(k) }
func (k fakeHardwarePublicKey) Marshal() []byte                     { return nil }
func (k fakeHardwarePublicKey) Verify([]byte, *ssh.Signature) error { return nil }

type fakeHardwareSigner struct {
	key   ssh.PublicKey
	calls int
}

func (s *fakeHardwareSigner) PublicKey() ssh.PublicKey { return s.key }
func (s *fakeHardwareSigner) Sign(io.Reader, []byte) (*ssh.Signature, error) {
	s.calls++
	return nil, errors.New("device rejected")
}
func (s *fakeHardwareSigner) SignWithAlgorithm(io.Reader, []byte, string) (*ssh.Signature, error) {
	s.calls++
	return nil, errors.New("device rejected")
}
func (s *fakeHardwareSigner) Algorithms() []string { return []string{s.key.Type()} }

func TestHardwareSignerStatusAndAlgorithmPreservation(t *testing.T) {
	for _, keyType := range []string{ssh.KeyAlgoSKED25519, ssh.KeyAlgoSKECDSA256, ssh.CertAlgoSKED25519v01, ssh.CertAlgoSKECDSA256v01} {
		t.Run(keyType, func(t *testing.T) {
			source := &fakeHardwareSigner{key: fakeHardwarePublicKey(keyType)}
			var statuses []bool
			signer := wrapHardwareSigner(source, func(waiting bool) { statuses = append(statuses, waiting) })
			multi, ok := signer.(ssh.MultiAlgorithmSigner)
			if !ok || !reflect.DeepEqual(multi.Algorithms(), source.Algorithms()) {
				t.Fatal("algorithm capabilities changed")
			}
			if _, err := multi.SignWithAlgorithm(nil, []byte("challenge"), keyType); err == nil {
				t.Fatal("device error lost")
			}
			if source.calls != 1 || !reflect.DeepEqual(statuses, []bool{true, false}) {
				t.Fatalf("calls=%d status=%v", source.calls, statuses)
			}
		})
	}
}

type stalledHardwareAgent struct {
	agent.Agent
	key       ssh.PublicKey
	requested chan struct{}
	release   chan struct{}
}

func (a *stalledHardwareAgent) List() ([]*agent.Key, error) {
	return []*agent.Key{{Format: a.key.Type(), Blob: a.key.Marshal()}}, nil
}
func (a *stalledHardwareAgent) Sign(ssh.PublicKey, []byte) (*ssh.Signature, error) {
	close(a.requested)
	<-a.release
	return nil, errors.New("device cancelled")
}

func TestHardwareAgentWaitStartsAfterServerAcceptsIdentityAndCancels(t *testing.T) {
	for _, keyType := range []string{ssh.KeyAlgoSKED25519, ssh.KeyAlgoSKECDSA256} {
		t.Run(keyType, func(t *testing.T) {
			st, vault, host, _ := newTestStoreVaultHost(t, "unused", false)
			listener := configureAgentFixture(t, host)
			var wire []byte
			if keyType == ssh.KeyAlgoSKED25519 {
				pub, _, _ := ed25519.GenerateKey(rand.Reader)
				wire = ssh.Marshal(struct {
					Type        string
					Key         []byte
					Application string
				}{keyType, pub, "ssh:"})
			} else {
				private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
				if err != nil {
					t.Fatal(err)
				}
				wire = ssh.Marshal(struct {
					Type, Curve string
					Key         []byte
					Application string
				}{keyType, "nistp256", elliptic.Marshal(private.Curve, private.X, private.Y), "ssh:"})
			}
			key, err := ssh.ParsePublicKey(wire)
			if err != nil {
				t.Fatal(err)
			}
			hardware := &stalledHardwareAgent{Agent: agent.NewKeyring(), key: key, requested: make(chan struct{}), release: make(chan struct{})}
			release := sync.OnceFunc(func() { close(hardware.release) })
			t.Cleanup(release)
			server := newMockSSHServer(t, "", "")
			server.cfg.PasswordCallback = nil
			accepted := make(chan struct{}, 1)
			server.cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, pub ssh.PublicKey) (*ssh.Permissions, error) {
				if pub.Type() != keyType {
					return nil, errors.New("wrong key")
				}
				accepted <- struct{}{}
				return &ssh.Permissions{}, nil
			}
			served := make(chan struct{})
			go func() {
				defer close(served)
				conn, err := listener.Accept()
				if err == nil {
					defer conn.Close()
					_ = agent.ServeAgent(hardware, conn)
				}
			}()
			cfg := BridgeConfig{Store: st, Vault: vault, Host: host, DialConn: server.dial}
			_, err = connectSSHEndpoint(context.Background(), cfg, *host, server.dial)
			var tofu *HostKeyUntrustedError
			if !errors.As(err, &tofu) {
				t.Fatalf("TOFU: %v", err)
			}
			select {
			case <-served:
				t.Fatal("agent used before trust")
			default:
			}
			trustFixtureHost(t, st, host, server.hostPubKey)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			statuses := make(chan bool, 2)
			cfg.OnHardwareSign = func(_ string, waiting bool) { statuses <- waiting }
			finished := make(chan error, 1)
			go func() { _, err := connectSSHEndpoint(ctx, cfg, *host, server.dial); finished <- err }()
			select {
			case <-accepted:
			case <-time.After(3 * time.Second):
				t.Fatal("server did not accept identity")
			}
			select {
			case <-hardware.requested:
			case <-time.After(3 * time.Second):
				t.Fatal("agent did not receive signature request")
			}
			select {
			case waiting := <-statuses:
				if !waiting {
					t.Fatal("unexpected status")
				}
			case <-time.After(time.Second):
				t.Fatal("no waiting status")
			}
			cancel()
			select {
			case err := <-finished:
				if err == nil {
					t.Fatal("cancel succeeded")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("cancellation did not close agent")
			}
			select {
			case waiting := <-statuses:
				if waiting {
					t.Fatal("unexpected status after cancellation")
				}
			default:
				t.Fatal("cancellation did not clear hardware wait")
			}
			release()
			select {
			case <-served:
			case <-time.After(time.Second):
				t.Fatal("agent failed to stop")
			}
		})
	}
}
