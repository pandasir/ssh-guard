package sshproxy

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"ssh-guard/internal/store"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

func TestValidateAndExpandProxyCommand(t *testing.T) {
	if err := ValidateProxyCommand("", nil); err == nil {
		t.Fatal("expected empty bin to fail")
	}
	if err := ValidateProxyCommand("aws", []string{"ssm", "%n"}); err == nil {
		t.Fatal("expected unsupported placeholder %n to fail")
	}
	if err := ValidateProxyCommand("aws", []string{"ssm", "trailing%"}); err == nil {
		t.Fatal("expected trailing % to fail")
	}
	args, err := ExpandProxyCommandArgs([]string{"access", "ssh", "--hostname", "%h", "--port", "%p", "--user", "%r", "100%%"}, "db.internal", "2222", "ops")
	if err != nil {
		t.Fatalf("ExpandProxyCommandArgs: %v", err)
	}
	want := []string{"access", "ssh", "--hostname", "db.internal", "--port", "2222", "--user", "ops", "100%"}
	for i := range want {
		if args[i] != want[i] {
			t.Fatalf("arg %d: got %q want %q", i, args[i], want[i])
		}
	}
}

type stdioNetConn struct {
	r io.ReadCloser
	w io.WriteCloser
}

func (c stdioNetConn) Read(p []byte) (int, error)         { return c.r.Read(p) }
func (c stdioNetConn) Write(p []byte) (int, error)        { return c.w.Write(p) }
func (c stdioNetConn) Close() error                       { _ = c.w.Close(); return c.r.Close() }
func (c stdioNetConn) LocalAddr() net.Addr                { return proxyCmdAddr("helper-local") }
func (c stdioNetConn) RemoteAddr() net.Addr               { return proxyCmdAddr("helper-remote") }
func (c stdioNetConn) SetDeadline(time.Time) error        { return nil }
func (c stdioNetConn) SetReadDeadline(time.Time) error    { return nil }
func (c stdioNetConn) SetWriteDeadline(time.Time) error   { return nil }

// TestProxyCommandHelperProcess serves a real SSH + SFTP server directly over
// os.Stdin/os.Stdout when invoked as a ProxyCommand child process.
func TestProxyCommandHelperProcess(t *testing.T) {
	if os.Getenv("SSH_GUARD_PROXYCMD_HELPER") != "1" {
		return
	}
	seedHex := os.Getenv("SSH_GUARD_PROXYCMD_SEED")
	root := os.Getenv("SSH_GUARD_PROXYCMD_ROOT")
	seed, err := hex.DecodeString(seedHex)
	if err != nil || len(seed) != ed25519.SeedSize {
		_, _ = os.Stderr.WriteString("invalid seed")
		os.Exit(2)
	}
	priv := ed25519.NewKeyFromSeed(seed)
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		os.Exit(3)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if string(pass) == "proxycmd-pass" {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("bad password")
		},
	}
	cfg.AddHostKey(signer)
	srv := &mockSSHServer{
		hostPubKey: signer.PublicKey(),
		cfg:        cfg,
		sftpHandler: func(ch ssh.Channel) {
			s, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(root))
			if err == nil {
				_ = s.Serve()
			}
		},
	}
	srv.handleConn(stdioNetConn{r: os.Stdin, w: os.Stdout})
	os.Exit(0)
}

func TestProxyCommandSSHSFTPAndCleanExit(t *testing.T) {
	seed := make([]byte, ed25519.SeedSize)
	for i := range seed {
		seed[i] = byte(i + 1)
	}
	priv := ed25519.NewKeyFromSeed(seed)
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	t.Setenv("SSH_GUARD_PROXYCMD_HELPER", "1")
	t.Setenv("SSH_GUARD_PROXYCMD_SEED", hex.EncodeToString(seed))
	t.Setenv("SSH_GUARD_PROXYCMD_ROOT", root)

	st, vault, host, _ := newTestStoreVaultHost(t, "proxycmd-pass", false)
	host.Address = "gateway.internal"
	host.Port = 2222
	host.RouteMode = store.RouteProxyCommand
	host.ProxyCmdBin = os.Args[0]
	host.ProxyCmdArgs = []string{"-test.run=^TestProxyCommandHelperProcess$", "--", "%h", "%p", "%r"}
	if err := testCredentialWriter(t, st, vault).UpdateHost(host); err != nil {
		t.Fatal(err)
	}
	trustFixtureHost(t, st, host, signer.PublicKey())

	live, err := DialSession(context.Background(), BridgeConfig{
		Host:  host,
		Store: st,
		Vault: vault,
	})
	if err != nil {
		t.Fatalf("DialSession via ProxyCommand failed: %v", err)
	}

	buf := make([]byte, len("STDOUT-HELLO\r\n"))
	if _, err := io.ReadFull(live, buf); err != nil || string(buf) != "STDOUT-HELLO\r\n" {
		t.Fatalf("unexpected SSH stdout over ProxyCommand: %q err=%v", string(buf), err)
	}

	if _, err := live.ListRemoteFiles(context.Background(), ""); err != nil {
		t.Fatalf("SFTP over ProxyCommand failed: %v", err)
	}

	if err := live.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if _, err := live.Write([]byte("after-close")); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("expected closed pipe after live.Close, got %v", err)
	}
}
