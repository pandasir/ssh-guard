package sshproxy

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"ssh-guard/internal/store"
)

func TestCertificateHandshakeAndPreDialRejection(t *testing.T) {
	st, vault, host, _ := newTestStoreVaultHost(t, "unused", false)
	_, private, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(private)
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}
	secret, err := vault.EncryptSecret(pem.EncodeToMemory(block))
	if err != nil {
		t.Fatal(err)
	}
	_, caPrivate, _ := ed25519.GenerateKey(rand.Reader)
	ca, _ := ssh.NewSignerFromKey(caPrivate)
	now := time.Now()
	cert := &ssh.Certificate{Key: signer.PublicKey(), CertType: ssh.UserCert, ValidAfter: uint64(now.Unix() - 1), ValidBefore: uint64(now.Unix() + 120)}
	if err := cert.SignCert(rand.Reader, ca); err != nil {
		t.Fatal(err)
	}
	if err := testCredentialWriter(t, st, vault).SaveSSHKey(store.SSHKey{Name: "cert", Secret: *secret, Certificate: string(ssh.MarshalAuthorizedKey(cert))}); err != nil {
		t.Fatal(err)
	}
	keys, err := st.ListSSHKeys()
	if err != nil || len(keys) != 1 {
		t.Fatalf("keys %v %v", keys, err)
	}
	host.AuthType = store.AuthPrivateKey
	host.SSHKeyID = keys[0].ID
	server := newMockSSHServer(t, "", "")
	server.cfg.PasswordCallback = nil
	server.cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if _, ok := key.(*ssh.Certificate); !ok {
			return nil, errors.New("uncertified key")
		}
		return &ssh.Permissions{}, nil
	}
	cfg := BridgeConfig{Store: st, Vault: vault, Host: host, DialConn: server.dial}
	_, err = connectSSHEndpoint(context.Background(), cfg, *host, server.dial)
	var untrusted *HostKeyUntrustedError
	if !errors.As(err, &untrusted) {
		t.Fatalf("expected TOFU: %v", err)
	}
	trustFixtureHost(t, st, host, server.hostPubKey)
	client, err := connectSSHEndpoint(context.Background(), cfg, *host, server.dial)
	if err != nil {
		t.Fatal(err)
	}
	client.Close()
	// Certificate authentication must still allow a configured second factor.
	host.KeyboardInteractive = true
	server.cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if _, ok := key.(*ssh.Certificate); !ok {
			return nil, errors.New("uncertified key")
		}
		return nil, &ssh.PartialSuccessError{Next: ssh.ServerAuthCallbacks{KeyboardInteractiveCallback: func(_ ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			answers, err := ask("", "", []string{"OTP"}, []bool{false})
			if err != nil || len(answers) != 1 || answers[0] != "123456" {
				return nil, errors.New("wrong OTP")
			}
			return &ssh.Permissions{}, nil
		}}}
	}
	prompted := false
	cfg.OnChallenge = func(context.Context, AuthChallenge) ([]string, error) {
		prompted = true
		return []string{"123456"}, nil
	}
	client, err = connectSSHEndpoint(context.Background(), cfg, *host, server.dial)
	if err != nil || !prompted {
		t.Fatalf("certificate with second factor: %v", err)
	}
	client.Close()
	// Changed host keys must still prevent user authentication.
	otherServer := newMockSSHServer(t, "", "")
	_, err = connectSSHEndpoint(context.Background(), cfg, *host, otherServer.dial)
	var mismatch *HostKeyMismatchError
	if !errors.As(err, &mismatch) {
		t.Fatalf("expected MITM rejection: %v", err)
	}
	for _, tc := range []struct {
		name          string
		after, before uint64
		kind          uint32
		wrong         bool
	}{
		{"expired", uint64(now.Unix() - 120), uint64(now.Unix() - 60), ssh.UserCert, false},
		{"future", uint64(now.Unix() + 60), uint64(now.Unix() + 120), ssh.UserCert, false},
		{"host", uint64(now.Unix() - 1), uint64(now.Unix() + 120), ssh.HostCert, false},
		{"mismatch", uint64(now.Unix() - 1), uint64(now.Unix() + 120), ssh.UserCert, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := *cert
			c.ValidAfter, c.ValidBefore, c.CertType = tc.after, tc.before, tc.kind
			if tc.wrong {
				_, other, _ := ed25519.GenerateKey(rand.Reader)
				wrong, _ := ssh.NewSignerFromKey(other)
				c.Key = wrong.PublicKey()
			}
			if err := c.SignCert(rand.Reader, ca); err != nil {
				t.Fatal(err)
			}
			if err := testCredentialWriter(t, st, vault).SaveSSHKey(store.SSHKey{ID: host.SSHKeyID, Name: "cert", Certificate: string(ssh.MarshalAuthorizedKey(&c)), CertificateSet: true}); err != nil {
				t.Fatal(err)
			}
			dialed := false
			_, err := connectSSHEndpoint(context.Background(), cfg, *host, func(context.Context, string) (net.Conn, error) {
				dialed = true
				return nil, errors.New("unexpected dial")
			})
			if err == nil || !strings.Contains(err.Error(), "证书") || dialed {
				t.Fatalf("err=%v dialed=%v", err, dialed)
			}
		})
	}
}
