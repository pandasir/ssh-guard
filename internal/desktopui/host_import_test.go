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

	"github.com/egoist/mygo/ui"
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
	view := ui.NewTester(app.View, 960, 640)

	openPreview := func() {
		t.Helper()
		view.Frame()
		clickNavigation(t, view, "筛选主机")
		if err := view.ChooseMenuItem("导入 OpenSSH 配置"); err != nil {
			t.Fatal(err)
		}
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
	view.Frame()
	if !view.HasText("路由待配置") {
		t.Fatalf("pending route hidden: %v", view.Texts())
	}
	if err := view.RightClick("选择主机 app"); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem("连接"); err == nil {
		t.Fatal("pending route allowed a connection from the sidebar")
	}
	view.CloseMenu()
	app.hosts = append(app.hosts,
		store.Host{ID: 21, Name: "pending-key", AuthType: store.AuthPending, IsBastion: true},
		store.Host{ID: 22, Name: "ready", AuthType: store.AuthAgent},
	)
	active := &SessionTab{id: 1, host: store.Host{ID: 23, Name: "current"}}
	app.addWorkspaceTab(active)
	view.Frame()
	if app.computeMenuState().hasBastions {
		t.Fatal("quick jump offered a bastion with pending credentials")
	}
	for _, item := range app.collectPaletteItems() {
		if item.hostID == h.ID || item.hostID == 21 || item.id == "action:quick_jump" {
			t.Fatalf("palette offered pending host: %s", item.title)
		}
	}
	clickNavigation(t, view, "选择主机分屏")
	if !view.HasText("ready") || view.HasText("pending-key") || view.HasText(h.Address) {
		t.Fatalf("split picker must only offer connectable hosts: %v", view.Texts())
	}
	view.Key(0, ui.KeyEscape)
	app.splitTerminalPane(active, h.ID, false)
	if len(app.tabs) != 1 || app.activeSessionTab() != active {
		t.Fatal("a stale selection opened a pane with a pending route")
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
