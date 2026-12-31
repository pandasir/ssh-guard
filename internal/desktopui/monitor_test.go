package desktopui

import (
	"encoding/base64"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

func connectedFixture(t *testing.T, server *testSSHServer) (*App, *SessionTab) {
	t.Helper()
	app := newUnlockedTestApp(t)
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	app.dialConnFn = server.dial
	app.openAddHostModal()
	app.hostModal.name, app.hostModal.address = "worker", "127.0.0.1"
	app.hostModal.username, app.hostModal.port = "ops", "22"
	app.hostModal.authType, app.hostModal.password = store.AuthPassword, "fixture"
	app.saveHostForm()
	if len(app.hosts) != 1 {
		t.Fatal(app.hostModal.errMsg)
	}
	id := app.hosts[0].ID
	if err := app.store.UpsertKnownHost(&store.KnownHost{HostID: id, KeyType: server.pubKey.Type(), Fingerprint: ssh.FingerprintSHA256(server.pubKey), PublicKeyBase64: base64.StdEncoding.EncodeToString(server.pubKey.Marshal())}); err != nil {
		t.Fatal(err)
	}
	app.runUI(func() { app.connectHost(id) })
	waitForDrawer(t, app, "fixture shell", func() bool { return app.activeSessionTab().status == "connected" })
	return app, app.activeSessionTab()
}

func TestMonitorReadsActiveLinuxChannelOnly(t *testing.T) {
	server := newTestSSHServer(t, "fixture")
	var polls atomic.Int32
	server.execOutput = func(command string) string {
		if !strings.Contains(command, "/proc/stat") || strings.Contains(command, "fixture") {
			t.Error("unexpected monitor request")
		}
		n := polls.Add(1)
		return fmt.Sprintf(`cpu %d 0 0 %d 0 0 0 0 100 100
MemTotal: 8000 kB
MemAvailable: 3000 kB
SwapTotal: 500 kB
SwapFree: 400 kB
uptime 986.1 34
load 0.7 0.5 0.2 1/322 123
@network
  eth0: %d 0 0 0 0 0 0 0 %d 0 0 0 0 0 0 0
@mounts
/dev/sda 2000 900 1100 45%% /srv/data
@processes
  22 10.4 512 nginx
`, n*20, n*80, n*8000, n*2000)
	}
	app, tab := connectedFixture(t, server)
	if polls.Load() != 0 {
		t.Fatal("monitor started without request")
	}
	view := ui.NewTester(app.View, 960, 640)
	view.Frame()
	clickNavigation(t, view, "资源监控")
	waitForDrawer(t, app, "Linux usage", func() bool { return app.monitor != nil && app.monitor.sample.CPU == 20 })
	view.Frame()
	app.runUI(func() {
		s := app.monitor.sample
		if s.MemoryUsed != 5000*1024 || s.SwapUsed != 100*1024 || s.Load[2] != 0.2 || s.SentPerSecond <= 0 || s.ReceivedPerSecond <= s.SentPerSecond || len(s.Disks) != 1 || len(s.Processes) != 1 {
			t.Errorf("invalid sample: %+v", s)
		}
	})
	if !view.HasText("nginx") || !view.HasText("/srv/data") {
		t.Fatalf("missing metrics: %v", view.Texts())
	}
	saveWorkspaceFrame(t, view, "monitor.png")
	app.runUI(func() {
		app.addWorkspaceTab(&SessionTab{id: 100, kind: tabKindLocal})
		if app.monitor != nil || tab.conn.liveSession() == nil {
			t.Error("pane switch leaked monitor or disconnected shell")
		}
		app.focusTerminalPane(tab)
		app.toggleMonitor(tab)
		app.LockVault("test")
		if app.monitor != nil {
			t.Error("monitor survived lock")
		}
	})
}
