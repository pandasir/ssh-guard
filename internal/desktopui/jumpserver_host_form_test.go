package desktopui

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func TestJumpServerHostFormDefaultsAndSave(t *testing.T) {
	app := newUnlockedTestApp(t)
	dialed := make(chan string, 1)
	app.dialConnFn = func(ctx context.Context, addr string) (net.Conn, error) {
		select {
		case dialed <- addr:
		case <-ctx.Done():
		}
		return nil, io.EOF
	}
	app.openAddHostModal()
	view := ui.NewTester(app.View, 960, 640)
	f := &app.hostModal
	clickNavigation(t, view, "JumpServer")
	if !f.isJumpServer || f.port != "2222" || f.authType != store.AuthPassword || !f.keyboardInteractive {
		t.Fatal("new JumpServer did not offer password, OTP and port 2222")
	}
	clickNavigation(t, view, "SSH 主机")
	if f.isJumpServer || f.port != "22" || f.authType != store.AuthPrivateKey || f.keyboardInteractive {
		t.Fatal("switching back did not restore SSH defaults")
	}
	f.routeMode = store.RoutePTYJump
	f.ptySecret = "unsubmitted-target-secret"
	clickNavigation(t, view, "JumpServer")
	clickNavigation(t, view, "SSH 主机")
	if f.routeMode != store.RoutePTYJump || f.ptySecret == "" {
		t.Fatal("switching the type lost the in-progress PTY draft")
	}
	clickNavigation(t, view, "JumpServer")
	clickNavigation(t, view, "路由与网络")
	if f.routeMode != store.RouteTCPJump || view.HasText("交互式 PTY 跳板") || view.HasText("标记为跳板机") {
		t.Fatal("a JumpServer should expose the route to the gateway itself")
	}
	clickNavigation(t, view, "连接与认证")
	f.name, f.address, f.username = "gateway", "192.0.2.10", "ops"
	f.password = "test-credential"
	f.port = "invalid"
	clickNavigation(t, view, "保存并获取资产")
	if !app.hostOpen || f.password == "" || f.errMsg == "" || len(app.hosts) != 0 {
		t.Fatal("validation must preserve the gateway draft")
	}
	f.port = ""
	clickNavigation(t, view, "保存并获取资产")
	if app.hostOpen || f.password != "" || f.ptySecret != "" || len(app.hosts) != 1 {
		t.Fatalf("gateway save failed: %s", f.errMsg)
	}
	h := app.hosts[0]
	if !h.IsJumpServer || !h.IsBastion || !h.KeyboardInteractive || h.Port != 2222 || h.HasPTYSecret {
		t.Fatal("saved gateway should only have its own login settings")
	}
	select {
	case addr := <-dialed:
		if addr != "192.0.2.10:2222" {
			t.Fatalf("asset lookup dialed %q", addr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("saving the first gateway did not start loading assets")
	}
}

func TestJumpServerHostFormEditIdentity(t *testing.T) {
	app := newUnlockedTestApp(t)
	h := store.Host{Name: "gateway", Address: "192.0.2.10", Port: 2200, Username: "ops", AuthType: store.AuthInteractive, IsJumpServer: true, IsBastion: true}
	id, err := testCredentialWriter(t, app).CreateHost(&h)
	if err != nil {
		t.Fatal(err)
	}
	h.ID = id
	if err := app.store.SaveJumpServerBookmark(store.JumpServerBookmark{BastionID: id, Address: "10.0.0.1", Manual: true}, h); err != nil {
		t.Fatal(err)
	}
	if err := app.loadHosts(); err != nil {
		t.Fatal(err)
	}
	app.openEditHostModal(app.hosts[0])
	view := ui.NewTester(app.View, 960, 640)
	f := &app.hostModal
	clickNavigation(t, view, "SSH 主机")
	const confirm = "确认清除原堡垒机的本地收藏、别名和手动资产"
	if !view.HasText(confirm) {
		t.Fatal("changing the gateway type should disclose removal of local references")
	}
	clickNavigation(t, view, "JumpServer")
	if view.HasText(confirm) || f.port != "2200" || f.authType != store.AuthInteractive || f.keyboardInteractive {
		t.Fatal("editing a gateway overwrote its custom settings")
	}
	f.username = "new-account"
	view.Frame()
	clickNavigation(t, view, "保存")
	if !app.hostOpen || f.errMsg == "" || !app.hasJumpServerBookmarks(id) {
		t.Fatal("changed gateway identity without confirming removal of local references")
	}
	clickNavigation(t, view, confirm)
	clickNavigation(t, view, "保存")
	if app.hostOpen || app.hasJumpServerBookmarks(id) || app.hosts[0].Username != "new-account" {
		t.Fatalf("confirmed identity change failed: %s", f.errMsg)
	}
}

func TestJumpServerHostFormKeepsUserSettings(t *testing.T) {
	app := newUnlockedTestApp(t)
	app.openAddHostModal()
	view := ui.NewTester(app.View, 960, 640)
	clickNavigation(t, view, "JumpServer")
	clickNavigation(t, view, "端口")
	view.Key(0, ui.KeyEnd)
	view.Type("3")
	clickNavigation(t, view, "Agent")
	clickNavigation(t, view, "允许 OTP 二次认证")
	clickNavigation(t, view, "SSH 主机")
	clickNavigation(t, view, "JumpServer")
	f := &app.hostModal
	if f.port != "22223" || f.authType != store.AuthAgent || f.keyboardInteractive {
		t.Fatalf("explicit choices were lost: port=%q auth=%q OTP=%t", f.port, f.authType, f.keyboardInteractive)
	}
}
