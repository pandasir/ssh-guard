package sshcert

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestCertificateValidation(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(priv)
	_, caPriv, _ := ed25519.GenerateKey(rand.Reader)
	ca, _ := ssh.NewSignerFromKey(caPriv)
	now := time.Now()
	cert := &ssh.Certificate{Key: signer.PublicKey(), CertType: ssh.UserCert, ValidAfter: uint64(now.Unix() - 1), ValidBefore: uint64(now.Unix() + 30)}
	if err := cert.SignCert(rand.Reader, ca); err != nil {
		t.Fatal(err)
	}
	parsed, normalized, err := Parse(string(ssh.MarshalAuthorizedKey(cert)))
	if err != nil || !strings.HasPrefix(normalized, "ssh-ed25519-cert-") {
		t.Fatalf("parse: %s %v", normalized, err)
	}
	if _, err := Pair(parsed, signer); err != nil {
		t.Fatal(err)
	}
	if err := ValidateTime(parsed, now); err != nil {
		t.Fatal(err)
	}
	_, wrongPriv, _ := ed25519.GenerateKey(rand.Reader)
	wrong, _ := ssh.NewSignerFromKey(wrongPriv)
	if _, err := Pair(parsed, wrong); err == nil {
		t.Fatal("accepted wrong key")
	}
	if ValidateTime(parsed, now.Add(-time.Minute)) == nil || ValidateTime(parsed, now.Add(time.Minute)) == nil {
		t.Fatal("accepted invalid time")
	}
	cert.CertType = ssh.HostCert
	if err := cert.SignCert(rand.Reader, ca); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Parse(string(ssh.MarshalAuthorizedKey(cert))); err == nil {
		t.Fatal("accepted host certificate")
	}
	if _, _, err := Parse(normalized + "\n" + normalized); err == nil {
		t.Fatal("accepted multiple certificates")
	}
}
