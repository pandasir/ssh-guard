package desktopui

import (
	"context"
	"encoding/base64"
	"time"

	"golang.org/x/crypto/ssh"
	"ssh-guard/internal/store"
	"strings"
	"testing"

	"ssh-guard/internal/sshproxy"

	"github.com/egoist/mygo/ui"
)

func TestSFTPPickerRejectsStaleDestination(t *testing.T) {
	for _, reason := range []string{"directory changed", "connection changed", "vault locked"} {
		t.Run(reason, func(t *testing.T) {
			live := new(sshproxy.LiveSession)
			panel := &remoteFilePanel{live: live, list: sshproxy.RemoteDirectory{Path: "/original"}, busy: true}
			tab := &SessionTab{id: 1, kind: tabKindSSH, status: "connected", conn: &TabConn{live: live}, remoteFiles: panel}
			other := &SessionTab{id: 2, kind: tabKindSSH, status: "connected"}
			app := &App{unlocked: true, tabs: []*SessionTab{tab, other}, activeTab: 1}
			switch reason {
			case "directory changed":
				panel.list.Path = "/different"
			case "connection changed":
				tab.conn.live = new(sshproxy.LiveSession)
			case "vault locked":
				app.unlocked = false
			}
			app.finishTransferPicker(tab, panel, "/original", fileTransfer{
				upload: true, local: "/local/example", remote: "/original/example",
			}, nil)
			if panel.cancel != nil || panel.pending != nil {
				t.Fatal("stale picker started or queued a transfer")
			}
			if app.unlocked && !strings.Contains(panel.status, "原会话或目录已变更") {
				t.Fatalf("missing stale-selection explanation: %q", panel.status)
			}
		})
	}
}

func TestSFTPPanelRendersWithTerminalTabs(t *testing.T) {
	live := new(sshproxy.LiveSession)
	sshTab := &SessionTab{
		id: 1, kind: tabKindSSH, status: "connected", conn: &TabConn{live: live},
		remoteFiles: &remoteFilePanel{live: live, list: sshproxy.RemoteDirectory{Path: "/example"}},
	}
	localTab := &SessionTab{id: 2, kind: tabKindLocal, status: "connected"}
	app := &App{unlocked: true, tabs: []*SessionTab{sshTab, localTab}}
	tester := ui.NewTester(app.renderWorkspace, 1180, 760)
	tester.Frame()
	if !tester.HasText("/example") || !tester.HasText("上传文件") {
		t.Fatalf("missing connected file panel: %v", tester.Texts())
	}
	app.activeTab = 1
	tester.Frame()
	if tester.HasText("/example") || tester.HasText("上传文件") || tester.HasText("远程文件") {
		t.Fatal("local tab exposed SSH file actions")
	}
}

func TestSFTPVaultLockSharesCleanupDeadline(t *testing.T) {
	server := newTestSSHServer(t, "password")
	server.sftpRequests = make(chan struct{}, 2)
	app, err := NewApp(Options{DataDir: t.TempDir(), DialConn: server.dial, SkipLoadVT: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Shutdown()
	app.unlockPass, app.unlockConfirm = "TestMasterPassword", "TestMasterPassword"
	app.submitUnlock()
	if !app.unlocked {
		t.Fatal(app.unlockErr)
	}
	app.openAddHostModal()
	app.hostModal.name = "sftp-stalled"
	app.hostModal.username = "user"
	app.hostModal.address = "127.0.0.1"
	app.hostModal.port = "22"
	app.hostModal.authType = store.AuthPassword
	app.hostModal.password = "password"
	app.saveHostForm()
	if len(app.hosts) != 1 {
		t.Fatalf("save host: %s", app.hostModal.errMsg)
	}
	host, err := app.store.GetHost(app.hosts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.store.UpsertKnownHost(&store.KnownHost{
		HostID: host.ID, KeyType: server.pubKey.Type(), Fingerprint: ssh.FingerprintSHA256(server.pubKey),
		PublicKeyBase64: base64.StdEncoding.EncodeToString(server.pubKey.Marshal()),
	}); err != nil {
		t.Fatal(err)
	}

	result := make(chan error, 2)
	for i := 0; i < 2; i++ {
		live, err := sshproxy.DialSession(context.Background(), sshproxy.BridgeConfig{
			Store: app.store, Vault: app.vault, Host: host, DialConn: server.dial,
		})
		if err != nil {
			t.Fatal(err)
		}
		conn := newTabConn(nil)
		conn.live = live
		app.tabs = append(app.tabs, &SessionTab{id: i + 1, kind: tabKindSSH, status: "connected", conn: conn})
		defer live.Close()
		go func() { _, err := live.ListRemoteFiles(context.Background(), ""); result <- err }()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-server.sftpRequests:
		case <-time.After(3 * time.Second):
			t.Fatal("SFTP requests did not reach the server")
		}
	}
	started := time.Now()
	app.LockVault("test shared cleanup budget")
	if elapsed := time.Since(started); elapsed > sshproxy.SFTPCleanupBudget+1500*time.Millisecond {
		t.Fatalf("lock took %s", elapsed)
	}
	if app.unlocked || app.vault.IsUnlocked() || len(app.tabs) != 0 {
		t.Fatal("vault and SSH tabs were not cleared")
	}
	for i := 0; i < 2; i++ {
		select {
		case err := <-result:
			if err == nil {
				t.Fatal("cancelled listing succeeded")
			}
		case <-time.After(time.Second):
			t.Fatal("closing SSH transports did not interrupt SFTP")
		}
	}
}
