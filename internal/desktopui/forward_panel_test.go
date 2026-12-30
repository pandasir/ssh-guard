package desktopui

import (
	"encoding/base64"
	"net"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

func TestForwardingDoesNotResumeOnReconnectAndStopsOnVaultLock(t *testing.T) {
	server := newTestSSHServer(t, "local-fixture-password")
	app, err := NewApp(Options{DataDir: t.TempDir(), DialConn: server.dial})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.unlockPass = "fixture-vault-pass"
	app.unlockConfirm = app.unlockPass
	app.submitUnlock()
	cipher, err := app.vault.EncryptSecret([]byte("local-fixture-password"))
	if err != nil {
		t.Fatal(err)
	}
	host := &store.Host{Name: "fixture", Address: "fixture.test", Port: 22, Username: "ops", AuthType: store.AuthPassword,
		EncSecretDEK: cipher.EncDEK, EncSecretData: cipher.EncSecret}
	host.ID, err = testCredentialWriter(t, app).CreateHost(host)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.store.UpsertKnownHost(&store.KnownHost{
		HostID: host.ID, KeyType: server.pubKey.Type(), Fingerprint: ssh.FingerprintSHA256(server.pubKey),
		PublicKeyBase64: base64.StdEncoding.EncodeToString(server.pubKey.Marshal()),
	}); err != nil {
		t.Fatal(err)
	}
	app.uiMu.Lock()
	app.connectHost(host.ID)
	app.uiMu.Unlock()
	connected := func(old *sshproxy.LiveSession) *sshproxy.LiveSession {
		t.Helper()
		var current *sshproxy.LiveSession
		waitCond(t, 2*time.Second, func() bool {
			app.uiMu.Lock()
			defer app.uiMu.Unlock()
			tab := app.activeSessionTab()
			if tab == nil {
				return false
			}
			current = tab.conn.liveSession()
			return current != nil && current != old
		}, "SSH fixture connection")
		return current
	}
	rule := store.ForwardRule{ID: 1, HostID: host.ID, Kind: store.ForwardDynamic, Listen: "127.0.0.1:0"}
	first := connected(nil)
	addr, err := first.StartForward(rule)
	if err != nil {
		t.Fatal(err)
	}
	app.uiMu.Lock()
	app.reconnectTab(app.activeSessionTab())
	app.uiMu.Unlock()
	assertForwardListenerClosed(t, addr)
	second := connected(first)
	if _, enabled := second.ActiveForward(rule.ID); enabled {
		t.Fatal("forwarding auto-started after reconnect")
	}
	addr, err = second.StartForward(rule)
	if err != nil {
		t.Fatal(err)
	}
	app.uiMu.Lock()
	app.LockVault("")
	app.uiMu.Unlock()
	assertForwardListenerClosed(t, addr)
}

func assertForwardListenerClosed(t *testing.T, address string) {
	t.Helper()
	if c, err := net.DialTimeout("tcp", address, 250*time.Millisecond); err == nil {
		c.Close()
		t.Fatalf("listener survived reconnect or lock: %s", address)
	}
}

func TestForwardPanelRuleDeleteConfirmAndRemoteOKPersistence(t *testing.T) {
	server := newTestSSHServer(t, "local-fixture-password")
	app, err := NewApp(Options{DataDir: t.TempDir(), DialConn: server.dial, SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.unlockPass = "fixture-vault-pass"
	app.unlockConfirm = app.unlockPass
	app.submitUnlock()
	cipher, err := app.vault.EncryptSecret([]byte("local-fixture-password"))
	if err != nil {
		t.Fatal(err)
	}
	host := &store.Host{Name: "fwd-host", Address: "fixture.test", Port: 22, Username: "ops", AuthType: store.AuthPassword,
		EncSecretDEK: cipher.EncDEK, EncSecretData: cipher.EncSecret}
	host.ID, err = testCredentialWriter(t, app).CreateHost(host)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.store.UpsertKnownHost(&store.KnownHost{
		HostID: host.ID, KeyType: server.pubKey.Type(), Fingerprint: ssh.FingerprintSHA256(server.pubKey),
		PublicKeyBase64: base64.StdEncoding.EncodeToString(server.pubKey.Marshal()),
	}); err != nil {
		t.Fatal(err)
	}
	app.connectHost(host.ID)
	waitCond(t, 2*time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		tab := app.activeSessionTab()
		return tab != nil && tab.conn.liveSession() != nil
	}, "connected")

	tab := app.activeSessionTab()
	if err := app.store.SaveForwardRule(store.ForwardRule{
		HostID: host.ID, Kind: store.ForwardRemote, Listen: "127.0.0.1:9000", Target: "127.0.0.1:8080",
	}); err != nil {
		t.Fatal(err)
	}
	app.openForwardPanel(tab)
	tester := ui.NewTester(app.View, 1100, 720)
	tester.Frame()

	// 2-step rule deletion
	if err := tester.Click("移除规则"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if rules, _ := app.store.ListForwardRules(host.ID); len(rules) != 1 {
		t.Fatal("first click removed rule without confirmation")
	}
	if err := tester.Click("确认移除"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if rules, _ := app.store.ListForwardRules(host.ID); len(rules) != 0 {
		t.Fatal("confirm remove did not delete rule")
	}

	// remoteOK persists across closing and reopening forward panel on the same tab
	if err := app.store.SaveForwardRule(store.ForwardRule{
		HostID: host.ID, Kind: store.ForwardRemote, Listen: "127.0.0.1:9001", Target: "127.0.0.1:8080",
	}); err != nil {
		t.Fatal(err)
	}
	app.refreshForwardPanel(app.forwardPanel)
	tester.Frame()
	if err := tester.Click("我已确认远端 SSH 服务允许并遵守回环绑定"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	app.forwardPanel = nil
	app.openForwardPanel(tab)
	if !app.forwardPanel.remoteOK {
		t.Fatal("remoteOK did not persist within active session")
	}
}
