package sshproxy

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"sync/atomic"
	"testing"

	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
)

func TestSharedKeyReplacementAffectsOnlyNewHandshakes(t *testing.T) {
	st, vault, legacy, _ := newTestStoreVaultHost(t, "legacy-password", true)
	server := newMockSSHServer(t, "legacy-password", "")
	makeKey := func() (store.SSHKey, string) {
		t.Helper()
		_, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		signer, err := ssh.NewSignerFromKey(private)
		if err != nil {
			t.Fatal(err)
		}
		block, err := ssh.MarshalPrivateKey(private, "")
		if err != nil {
			t.Fatal(err)
		}
		secret, err := vault.EncryptSecret(pem.EncodeToMemory(block))
		if err != nil {
			t.Fatal(err)
		}
		return store.SSHKey{Name: "shared", Secret: *secret}, ssh.FingerprintSHA256(signer.PublicKey())
	}
	first, original := makeKey()
	second, replacement := makeKey()
	var expected atomic.Value
	expected.Store(original)
	server.cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if ssh.FingerprintSHA256(key) != expected.Load().(string) {
			return nil, errors.New("unknown user key")
		}
		return &ssh.Permissions{}, nil
	}
	if err := testCredentialWriter(t, st, vault).SaveSSHKey(first); err != nil {
		t.Fatal(err)
	}
	keys, err := st.ListSSHKeys()
	if err != nil || len(keys) != 1 {
		t.Fatalf("key lookup: %v", err)
	}
	keyID := keys[0].ID
	var hosts []*store.Host
	for _, name := range []string{"first", "second"} {
		h := &store.Host{Name: name, Address: legacy.Address, Port: legacy.Port, Username: legacy.Username, AuthType: store.AuthPrivateKey, SSHKeyID: keyID}
		h.ID, err = testCredentialWriter(t, st, vault).CreateHost(h)
		if err != nil {
			t.Fatal(err)
		}
		hosts = append(hosts, h)
	}
	for _, h := range append(hosts, legacy) {
		if err := st.UpsertKnownHost(&store.KnownHost{
			HostID: h.ID, Address: h.Address, Port: h.Port, KeyType: server.hostPubKey.Type(),
			Fingerprint: ssh.FingerprintSHA256(server.hostPubKey), PublicKeyBase64: base64.StdEncoding.EncodeToString(server.hostPubKey.Marshal()),
		}); err != nil {
			t.Fatal(err)
		}
	}
	connect := func(h *store.Host) *LiveSession {
		t.Helper()
		live, err := DialSession(context.Background(), BridgeConfig{Host: h, Store: st, Vault: vault, DialConn: server.dial})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { live.Close() })
		return live
	}
	old := connect(hosts[0])
	connect(hosts[1])
	if err := st.DeleteSSHKey(keyID); !errors.Is(err, store.ErrSSHKeyInUse) {
		t.Fatalf("referenced key was not protected: %v", err)
	}
	second.ID = keyID
	if err := testCredentialWriter(t, st, vault).SaveSSHKey(second); err != nil {
		t.Fatal(err)
	}
	expected.Store(replacement)
	connect(hosts[0])
	connect(hosts[1])
	connect(legacy)
	if _, err := old.Write([]byte("echo fixture\n")); err != nil {
		t.Fatalf("updating shared key closed an established session: %v", err)
	}
}
