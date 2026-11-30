package sshproxy

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"net"
	"slices"
	"testing"
	"time"

	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
)

func TestInteractiveAuthRoundsAndPublicKeyFollowUp(t *testing.T) {
	for _, auth := range []store.AuthType{store.AuthInteractive, store.AuthPrivateKey} {
		t.Run(string(auth), func(t *testing.T) {
			st, vault, host, _ := newTestStoreVaultHost(t, "unused", false)
			server := newMockSSHServer(t, "", "")
			server.cfg.PasswordCallback = nil
			serverChallenge := func(_ ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
				first, err := ask("ops", "Authenticate", []string{"Account alias", "PIN"}, []bool{true, false})
				if err != nil || !slices.Equal(first, []string{"ops-a", "fixture-pin"}) {
					return nil, errors.New("wrong first round")
				}
				second, err := ask("ops", "Second round", []string{"OTP"}, []bool{false})
				if err != nil || !slices.Equal(second, []string{"fixture-otp"}) {
					return nil, errors.New("wrong second round")
				}
				return &ssh.Permissions{}, nil
			}
			host.AuthType = auth
			if auth == store.AuthInteractive {
				server.cfg.KeyboardInteractiveCallback = serverChallenge
			} else {
				_, key, err := ed25519.GenerateKey(rand.Reader)
				if err != nil {
					t.Fatal(err)
				}
				block, err := ssh.MarshalPrivateKey(key, "")
				if err != nil {
					t.Fatal(err)
				}
				env, err := vault.EncryptSecret(pem.EncodeToMemory(block))
				if err != nil {
					t.Fatal(err)
				}
				signer, err := ssh.NewSignerFromKey(key)
				if err != nil {
					t.Fatal(err)
				}
				server.cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, public ssh.PublicKey) (*ssh.Permissions, error) {
					if ssh.FingerprintSHA256(public) != ssh.FingerprintSHA256(signer.PublicKey()) {
						return nil, errors.New("wrong first factor")
					}
					return nil, &ssh.PartialSuccessError{Next: ssh.ServerAuthCallbacks{KeyboardInteractiveCallback: serverChallenge}}
				}
				host.EncSecretDEK, host.EncSecretData = env.EncDEK, env.EncSecret
				host.KeyboardInteractive = true
			}
			trustFixtureHost(t, st, host, server.hostPubKey)
			rounds := 0
			live, err := DialSession(context.Background(), BridgeConfig{Host: host, Store: st, Vault: vault, DialConn: server.dial,
				OnChallenge: func(_ context.Context, p AuthChallenge) ([]string, error) {
					rounds++
					if p.HostID != host.ID || p.Endpoint != "127.0.0.1:2222" {
						t.Fatalf("wrong authentication endpoint: %+v", p)
					}
					if rounds == 1 {
						if !slices.Equal(p.Echo, []bool{true, false}) || p.Instruction != "Authenticate" {
							t.Fatalf("wrong first round: %+v", p)
						}
						return []string{"ops-a", "fixture-pin"}, nil
					}
					if !slices.Equal(p.Echo, []bool{false}) {
						t.Fatalf("wrong second round: %+v", p)
					}
					return []string{"fixture-otp"}, nil
				},
			})
			if err != nil || rounds != 2 {
				t.Fatalf("SSH rounds = %d, error = %v", rounds, err)
			}
			defer live.Close()
		})
	}
}

func TestInteractiveAuthCancellationAndTransportLoss(t *testing.T) {
	for _, loseTransport := range []bool{false, true} {
		st, vault, host, _ := newTestStoreVaultHost(t, "unused", false)
		host.AuthType = store.AuthInteractive
		server := newMockSSHServer(t, "", "")
		server.cfg.PasswordCallback = nil
		server.cfg.KeyboardInteractiveCallback = func(_ ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			_, err := ask("ops", "", []string{"OTP"}, []bool{false})
			return nil, err
		}
		trustFixtureHost(t, st, host, server.hostPubKey)
		ctx, cancel := context.WithCancel(context.Background())
		result := make(chan error, 1)
		started := make(chan struct{})
		client, peer := newBufferedConnPair()
		go server.handleConn(peer)
		go func() {
			_, err := DialSession(ctx, BridgeConfig{Host: host, Store: st, Vault: vault,
				DialConn: func(context.Context, string) (net.Conn, error) { return client, nil },
				OnChallenge: func(ctx context.Context, _ AuthChallenge) ([]string, error) {
					close(started)
					<-ctx.Done()
					return nil, ctx.Err()
				},
			})
			result <- err
		}()
		select {
		case <-started:
		case <-time.After(time.Second):
			cancel()
			t.Fatal("no challenge appeared")
		}
		if loseTransport {
			peer.Close()
		} else {
			cancel()
		}
		select {
		case err := <-result:
			if err == nil {
				t.Fatal("interrupted handshake succeeded")
			}
		case <-time.After(time.Second):
			cancel()
			t.Fatal("interrupted challenge retained the handshake")
		}
		cancel()
	}
}
