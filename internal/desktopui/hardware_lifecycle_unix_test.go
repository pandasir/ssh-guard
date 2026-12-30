//go:build !windows

package desktopui

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"ssh-guard/internal/store"
)

type stalledLifecycleAgent struct {
	agent.Agent
	key              ssh.PublicKey
	entered, release chan struct{}
}

func (a *stalledLifecycleAgent) List() ([]*agent.Key, error) {
	return []*agent.Key{{Format: a.key.Type(), Blob: a.key.Marshal()}}, nil
}
func (a *stalledLifecycleAgent) Sign(ssh.PublicKey, []byte) (*ssh.Signature, error) {
	close(a.entered)
	<-a.release
	return nil, errors.New("cancelled")
}

func TestHardwareSigningDrainedBeforeVaultLockAndExit(t *testing.T) {
	for _, action := range []string{"rejected", "lock", "rotate", "exit"} {
		t.Run(action, func(t *testing.T) {
			dir, err := os.MkdirTemp("", "sg-life-")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(dir)
			socket := filepath.Join(dir, "agent.sock")
			listener, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			t.Setenv("SSH_AUTH_SOCK", socket)
			pub, _, _ := ed25519.GenerateKey(rand.Reader)
			key, err := ssh.ParsePublicKey(ssh.Marshal(struct {
				Type        string
				Key         []byte
				Application string
			}{ssh.KeyAlgoSKED25519, pub, "ssh:"}))
			if err != nil {
				t.Fatal(err)
			}
			hardware := &stalledLifecycleAgent{Agent: agent.NewKeyring(), key: key, entered: make(chan struct{}), release: make(chan struct{})}
			release := sync.OnceFunc(func() { close(hardware.release) })
			defer release()
			served := make(chan struct{})
			go func() {
				defer close(served)
				conn, err := listener.Accept()
				if err == nil {
					defer conn.Close()
					_ = agent.ServeAgent(hardware, conn)
				}
			}()
			_, hostPrivate, _ := ed25519.GenerateKey(rand.Reader)
			hostSigner, _ := ssh.NewSignerFromKey(hostPrivate)
			config := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
				if k.Type() != ssh.KeyAlgoSKED25519 {
					return nil, errors.New("wrong key")
				}
				return &ssh.Permissions{}, nil
			}}
			config.AddHostKey(hostSigner)
			serverListener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer serverListener.Close()
			go func() {
				conn, err := serverListener.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				sshConn, _, _, err := ssh.NewServerConn(conn, config)
				if err == nil {
					sshConn.Close()
				}
			}()
			dial := func(ctx context.Context, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "tcp", serverListener.Addr().String())
			}

			app, err := NewApp(Options{DataDir: t.TempDir(), DialConn: dial})
			if err != nil {
				t.Fatal(err)
			}
			defer app.Shutdown()
			app.unlockPass, app.unlockConfirm = "hardware-lifecycle-test", "hardware-lifecycle-test"
			app.submitUnlock()
			host := store.Host{Name: "hardware", Address: "localhost", Port: 22, Username: "user", AuthType: store.AuthAgent, AgentProvider: store.AgentOpenSSH}
			host.ID, err = testCredentialWriter(t, app).CreateHost(&host)
			if err != nil {
				t.Fatal(err)
			}
			err = app.store.UpsertKnownHost(&store.KnownHost{HostID: host.ID, Address: host.Address, Port: host.Port, KeyType: hostSigner.PublicKey().Type(), Fingerprint: ssh.FingerprintSHA256(hostSigner.PublicKey()), PublicKeyBase64: base64.StdEncoding.EncodeToString(hostSigner.PublicKey().Marshal())})
			if err != nil {
				t.Fatal(err)
			}
			app.connectHost(host.ID)
			select {
			case <-hardware.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("hardware signing did not start")
			}
			waitCond(t, 3*time.Second, func() bool {
				app.uiMu.Lock()
				defer app.uiMu.Unlock()
				tab := app.activeSessionTab()
				return tab != nil && tab.hardwareWaiting
			}, "hardware wait shown in the connection tab")
			if action == "rejected" {
				release()
				waitCond(t, 3*time.Second, func() bool {
					app.uiMu.Lock()
					defer app.uiMu.Unlock()
					tab := app.activeSessionTab()
					return tab != nil && tab.status == "error" && !tab.hardwareWaiting
				}, "rejected hardware signing cleared the wait")
				return
			}
			done := make(chan struct{})
			go func() {
				if action == "lock" {
					app.uiMu.Lock()
					app.LockVault("test")
					app.uiMu.Unlock()
				} else if action == "rotate" {
					app.uiMu.Lock()
					app.openVaultDialog(vaultRotate)
					d := app.vaultDialog
					d.current, d.next, d.confirm = "hardware-lifecycle-test", "hardware-lifecycle-next", "hardware-lifecycle-next"
					app.startVaultAction(d)
					app.uiMu.Unlock()
					for {
						app.uiMu.Lock()
						finished := app.vaultDialog == nil
						app.uiMu.Unlock()
						if finished {
							break
						}
						time.Sleep(10 * time.Millisecond)
					}
				} else {
					app.Shutdown()
				}
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(15 * time.Second):
				release()
				t.Fatal("vault lifecycle stalled on hardware signing")
			}
			if app.vault.IsUnlocked() {
				t.Fatal("vault key survived lifecycle action")
			}
			release()
			select {
			case <-served:
			case <-time.After(3 * time.Second):
				t.Fatal("agent did not stop")
			}
		})
	}
}
