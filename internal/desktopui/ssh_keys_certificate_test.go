package desktopui

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"ssh-guard/internal/store"
)

func TestSSHKeyEditorCertificatePairAndRemoval(t *testing.T) {
	app, err := NewApp(Options{DataDir: t.TempDir(), SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.unlockPass, app.unlockConfirm = "certificate-test-password", "certificate-test-password"
	app.submitUnlock()
	_, private, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(private)
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}
	_, caPrivate, _ := ed25519.GenerateKey(rand.Reader)
	ca, _ := ssh.NewSignerFromKey(caPrivate)
	cert := &ssh.Certificate{Key: signer.PublicKey(), CertType: ssh.UserCert, ValidAfter: uint64(time.Now().Unix() - 1), ValidBefore: ssh.CertTimeInfinity}
	if err := cert.SignCert(rand.Reader, ca); err != nil {
		t.Fatal(err)
	}
	app.openSSHKeyEditor()
	e := app.sshKeyEditor
	e.name, e.privateKey, e.certificate = "key", string(pem.EncodeToMemory(block)), string(ssh.MarshalAuthorizedKey(cert))
	app.saveEditorSSHKey(e)
	if e.err != "" {
		t.Fatal(e.err)
	}
	keys, err := app.store.ListSSHKeys()
	if err != nil || len(keys) != 1 {
		t.Fatalf("keys %v %v", keys, err)
	}
	app.selectEditorSSHKey(e, keys[0])
	if e.certificate == "" {
		t.Fatal("certificate missing")
	}
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	badBlock, _ := ssh.MarshalPrivateKey(other, "")
	e.privateKey = string(pem.EncodeToMemory(badBlock))
	app.saveEditorSSHKey(e)
	if e.err == "" {
		t.Fatal("mismatched replacement accepted")
	}
	saved, err := app.store.GetSSHKey(keys[0].ID)
	if err != nil || saved.Certificate == "" {
		t.Fatal("existing pair lost")
	}
	app.selectEditorSSHKey(e, store.HostLabel{ID: keys[0].ID, Name: "key"})
	e.certificate = ""
	app.saveEditorSSHKey(e)
	saved, err = app.store.GetSSHKey(keys[0].ID)
	if err != nil || saved.Certificate != "" {
		t.Fatalf("certificate not removed: %+v %v", saved, err)
	}
}
