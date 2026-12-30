package desktopui

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
)

func TestNativeHostImportConfirmationAndPendingRoutes(t *testing.T) {
	root := t.TempDir()
	configFile := filepath.Join(root, "config")
	keyFile := filepath.Join(root, "private key")
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	privateBlock, err := ssh.MarshalPrivateKey(privateKey, "import fixture")
	if err != nil {
		t.Fatal(err)
	}
	keyData := pem.EncodeToMemory(privateBlock)
	if err := os.WriteFile(keyFile, keyData, 0o600); err != nil {
		t.Fatal(err)
	}
	content := fmt.Sprintf("Host app\n  HostName app.example\n  User deploy\n  IdentityFile %q\n  ProxyJump omitted\nHost omitted\n  User deploy\n", filepath.ToSlash(keyFile))
	if err := os.WriteFile(configFile, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	app, err := NewApp(Options{DataDir: filepath.Join(root, "app"), SkipLoadVT: true,
		PickConfigFn: func() (string, error) { return configFile, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	meta, err := app.vault.Setup("fixture-vault-pass")
	if err != nil {
		t.Fatal(err)
	}
	if err := app.store.SaveVaultMeta(meta); err != nil {
		t.Fatal(err)
	}
	app.unlocked = true

	openPreview := func() {
		t.Helper()
		app.uiMu.Lock()
		app.openHostImport()
		app.uiMu.Unlock()
		waitCond(t, 2*time.Second, func() bool {
			app.uiMu.Lock()
			defer app.uiMu.Unlock()
			return app.hostImport != nil && !app.hostImport.busy
		}, "OpenSSH import preview")
	}
	openPreview()
	app.uiMu.Lock()
	app.closeHostImport()
	app.uiMu.Unlock()
	if hosts, err := app.store.ListHosts(); err != nil || len(hosts) != 0 {
		t.Fatalf("cancelled import saved hosts: %v", err)
	}

	openPreview()
	app.uiMu.Lock()
	state := app.hostImport
	if state.err != "" || len(state.rows) != 2 {
		app.uiMu.Unlock()
		t.Fatalf("invalid preview: %s", state.err)
	}
	state.rows[0].identity = keyFile
	state.rows[1].selected = false
	app.commitHostImport(state)
	app.uiMu.Unlock()
	waitCond(t, 2*time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		return app.hostImport == nil
	}, "OpenSSH import commit")
	hosts, err := app.store.ListHosts()
	if err != nil || len(hosts) != 1 {
		t.Fatalf("imported hosts = %d, %v", len(hosts), err)
	}
	h := hosts[0]
	if h.Name != "app" || !h.RoutePending || h.SSHKeyID == 0 || len(h.JumpIDs) != 0 || h.AuthType != store.AuthPrivateKey {
		t.Fatalf("unexpected imported host: %s, pending %t, shared key %d", h.Name, h.RoutePending, h.SSHKeyID)
	}
	if _, err := sshproxy.DialSession(context.Background(), sshproxy.BridgeConfig{
		Store: app.store, Vault: app.vault, Host: &h,
		DialConn: func(context.Context, string) (net.Conn, error) {
			t.Fatal("dialed before a pending route was confirmed")
			return nil, nil
		},
	}); err == nil {
		t.Fatal("pending route wasn't rejected")
	}
	if err := testCredentialWriter(t, app).ImportHosts(context.Background(), []store.ImportHost{
		{Host: store.Host{Name: "new", Address: "new.example", Port: 22, Username: "deploy", AuthType: store.AuthPending}},
		{Host: h},
	}); err == nil {
		t.Fatal("an inventory conflict wasn't rechecked at commit")
	}
	if hosts, err := app.store.ListHosts(); err != nil || len(hosts) != 1 {
		t.Fatalf("conflicting import partially committed: %v", err)
	}
}
