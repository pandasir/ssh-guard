package store

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"ssh-guard/internal/crypto"
)

func TestCertificateBackupRestoresPairAndReferences(t *testing.T) {
	source, vault, _ := backupTestSource(t)
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(priv)
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	secret, err := vault.EncryptSecret(pem.EncodeToMemory(block))
	if err != nil {
		t.Fatal(err)
	}
	_, caPriv, _ := ed25519.GenerateKey(rand.Reader)
	ca, _ := ssh.NewSignerFromKey(caPriv)
	cert := &ssh.Certificate{Key: signer.PublicKey(), CertType: ssh.UserCert, ValidAfter: uint64(time.Now().Unix() - 1), ValidBefore: ssh.CertTimeInfinity}
	if err := cert.SignCert(rand.Reader, ca); err != nil {
		t.Fatal(err)
	}
	certText := string(ssh.MarshalAuthorizedKey(cert))
	keyID, err := createSSHKey(source.db, SSHKey{Name: "cert-key", Secret: *secret, Certificate: certText})
	if err != nil {
		t.Fatal(err)
	}
	host := Host{Name: "certificate host", Address: "example.test", Port: 22, Username: "user", AuthType: AuthPrivateKey, SSHKeyID: keyID}
	host.ID, err = testCredentialWriter(t, source, vault).CreateHost(&host)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "backup")
	if err := source.ExportVault(t.Context(), vault, backupTestPass, path); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	cipher, err := crypto.ReadBackupCipher(file, backupTestPass)
	if err != nil {
		t.Fatal(err)
	}
	defer cipher.Close()
	if cipher.Version() != 2 {
		t.Fatalf("version %d", cipher.Version())
	}
	target := backupTestStore(t)
	if err := target.RestoreVault(t.Context(), path, backupTestPass, backupTestNext); err != nil {
		t.Fatal(err)
	}
	restored, err := target.GetSSHKey(keyID)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Certificate != certText {
		t.Fatalf("certificate lost: %q", restored.Certificate)
	}
	restoredHost, err := target.GetHost(host.ID)
	if err != nil || restoredHost.SSHKeyID != keyID {
		t.Fatalf("host reference: %+v %v", restoredHost, err)
	}
	// A valid but unrelated certificate must roll back the entire restore.
	_, otherPrivate, _ := ed25519.GenerateKey(rand.Reader)
	otherSigner, _ := ssh.NewSignerFromKey(otherPrivate)
	mismatch := *cert
	mismatch.Key = otherSigner.PublicKey()
	if err := mismatch.SignCert(rand.Reader, ca); err != nil {
		t.Fatal(err)
	}
	if _, err := source.db.Exec("UPDATE ssh_keys SET certificate = ? WHERE id = ?", string(ssh.MarshalAuthorizedKey(&mismatch)), keyID); err != nil {
		t.Fatal(err)
	}
	badPath := filepath.Join(t.TempDir(), "mismatch")
	if err := source.ExportVault(t.Context(), vault, backupTestPass, badPath); err != nil {
		t.Fatal(err)
	}
	empty := backupTestStore(t)
	if err := empty.RestoreVault(t.Context(), badPath, backupTestPass, backupTestNext); !errors.Is(err, crypto.ErrInvalidBackup) {
		t.Fatalf("mismatched cert accepted: %v", err)
	}
	if err := checkVaultEmpty(t.Context(), empty.db); err != nil {
		t.Fatalf("failed restore left data: %v", err)
	}
}
