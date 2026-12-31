package desktopui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
)

func TestJumpServerInventoryAndAccountSelection(t *testing.T) {
	app := newUnlockedTestApp(t)
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	server := newTestSSHServer(t, "unused")
	server.cfg.PasswordCallback = nil
	var logins atomic.Int32
	server.cfg.KeyboardInteractiveCallback = func(_ ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
		answers, err := ask("ops", "JumpServer MFA", []string{"OTP"}, []bool{false})
		if err != nil || len(answers) != 1 || answers[0] != "123456" {
			return nil, errors.New("wrong challenge answer")
		}
		logins.Add(1)
		return &ssh.Permissions{}, nil
	}
	account := make(chan string, 1)
	server.shellHandler = func(ch ssh.Channel) {
		reader := bufio.NewReader(ch)
		io.WriteString(ch, "JumpServer\r\nOpt> ")
		input, _ := reader.ReadString('\r')
		if input != "p\r" {
			return
		}
		io.WriteString(ch, "ID | 名称 | 地址 | 组织\r\n5 | prod-api | 10.0.0.8 | 生产环境\r\n2 | test-db | 10.0.0.9 | 测试环境\r\n[Host]> ")
		if line, _ := reader.ReadString('\r'); line != "5\r" {
			return
		}
		io.WriteString(ch, "ID | Name | Username\r\n1 | 管理员 | root\r\n7 | 审计 | reader\r\nAccount> ")
		line, _ := reader.ReadString('\r')
		account <- line
		io.WriteString(ch, "\r\nreader@prod-api:~$ ")
		io.Copy(io.Discard, reader)
	}
	app.dialConnFn = server.dial
	app.openAddHostModal()
	view := ui.NewTester(app.View, 960, 640)
	clickNavigation(t, view, "JumpServer")
	clickNavigation(t, view, "交互认证")
	app.hostModal.name, app.hostModal.address, app.hostModal.username = "公司堡垒机", "jump.example", "ops"
	view.Frame()
	saveWorkspaceFrame(t, view, "jumpserver-form.png")
	clickNavigation(t, view, "保存并获取资产")
	waitForDrawer(t, app, "JumpServer host key", func() bool { return app.tofuPending != nil })
	view.Frame()
	clickNavigation(t, view, "确认指纹无误并信任")
	waitForDrawer(t, app, "JumpServer OTP", func() bool { return app.jumpServerAuthPrompt() != nil })
	view.Frame()
	if !view.HasText("JumpServer MFA") || len(app.tabs) != 0 {
		t.Fatal("inventory must prompt without opening a terminal")
	}
	view.Type("123456")
	view.Key(0, ui.KeyEnter)
	tree := app.jumpServers[app.hosts[0].ID]
	waitForDrawer(t, app, "JumpServer inventory", func() bool { return tree.load == nil })
	view.Frame()
	if len(tree.rows) != 2 || !view.HasText("生产环境") || !view.HasText("test-db") {
		t.Fatalf("inventory: %q error %q", view.Texts(), tree.loadError)
	}
	choose := func(label, action string) {
		t.Helper()
		if err := view.RightClick(label); err != nil {
			t.Fatal(err)
		}
		if err := view.ChooseMenuItem(action); err != nil {
			t.Fatal(err)
		}
		view.Frame()
	}
	choose("选择资产 prod-api", "收藏")
	if !view.HasText("我的收藏") {
		t.Fatal("missing favorites")
	}
	choose("选择资产 prod-api", "设置别名…")
	view.Type("生产 API")
	clickNavigation(t, view, "保存")
	choose("选择主机 公司堡垒机", "手动添加资产")
	view.Type("10.0.0.10")
	clickNavigation(t, view, "保存")
	if len(app.hosts) != 1 || len(tree.rows) != 3 || len(tree.bookmarks) != 2 || !view.HasText("生产 API") {
		t.Fatalf("local references: %v %v", tree.bookmarks, view.Texts())
	}
	saveWorkspaceFrame(t, view, "jumpserver-assets.png")
	clickNavigation(t, view, "折叠 公司堡垒机")
	clickNavigation(t, view, "搜索主机")
	view.Type("10.0.0.8")
	view.Frame()
	row, ok := view.Find("选择资产 生产 API")
	if !ok || view.HasText("test-db") {
		t.Fatalf("filtered collapsed inventory: %v", view.Texts())
	}
	for range 2 {
		view.ClickAt(row.X+16, row.Y+row.H/2)
	}
	waitForDrawer(t, app, "JumpServer account", func() bool { return len(app.tabs) == 1 && app.activeSessionTab().authPrompt != nil })
	view.Frame()
	saveWorkspaceFrame(t, view, "jumpserver-account.png")
	clickNavigation(t, view, "审计 · reader")
	select {
	case chosen := <-account:
		if chosen != "7\r" || logins.Load() != 1 {
			t.Fatalf("account=%q, SSH logins=%d", chosen, logins.Load())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("selected account not sent")
	}
	app.runUI(func() {
		pane := app.activeSessionTab()
		if !pane.ephemeral || pane.host.RouteMode != store.RoutePTYJump || pane.host.Name != "生产 API" || pane.authPrompt != nil {
			t.Error("asset was not opened as an ephemeral PTY")
		}
		if pane.supportsSSHChannels() {
			t.Error("an asset must not expose the gateway's SFTP or forwarding controls")
		}
		app.LockVault("")
		if len(app.jumpServers) != 0 || app.jumpPool.ActiveCount() != 0 || app.jumpEditor != nil {
			t.Error("vault lock retained an inventory")
		}
	})
}

func TestJumpServerRefreshCancellationAndManualTarget(t *testing.T) {
	app := newUnlockedTestApp(t)
	host := store.Host{Name: "bastion", Address: "jump.example", Port: 2222, Username: "ops", IsJumpServer: true, AuthType: store.AuthInteractive}
	id, err := testCredentialWriter(t, app).CreateHost(&host)
	if err != nil {
		t.Fatal(err)
	}
	host.ID = id
	if err = app.store.SaveJumpServerBookmark(store.JumpServerBookmark{BastionID: id, Address: "web", Manual: true, Favorite: true, Alias: "app"}, host); err != nil {
		t.Fatal(err)
	}
	if err = app.loadHosts(); err != nil {
		t.Fatal(err)
	}
	tree := app.jumpServers[id]
	if len(tree.rows) != 1 || tree.loaded || tree.expanded {
		t.Fatal("expected lazy inventory with one local bookmark")
	}
	started := make(chan struct{})
	canceled := make(chan struct{})
	app.dialConnFn = func(ctx context.Context, _ string) (net.Conn, error) {
		close(started)
		<-ctx.Done()
		close(canceled)
		return nil, ctx.Err()
	}
	view := ui.NewTester(app.View, 960, 640)
	clickNavigation(t, view, "展开 bastion")
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("expand did not load assets")
	}
	clickNavigation(t, view, "折叠 bastion")
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("collapse did not cancel")
	}
	app.runUI(func() {
		tree.assets = []sshproxy.JumpServerAsset{{Name: "web", Address: "10.0.0.1"}}
		tree.loaded = true
		tree.rebuildRows()
		if len(tree.rows) != 1 || tree.rows[0].name() != "app" || tree.load != nil || tree.loadError != "" {
			t.Error("manual and discovered assets not merged or canceled result leaked")
		}
		app.openQuickJumpModal(id)
	})
	view.Frame()
	if !view.HasText("资产名称或 IP") || view.HasText("认证方式") {
		t.Fatal("quick jump still requires target credentials")
	}
	app.runUI(func() {
		app.closeQuickJumpModal()
		app.invalidateJumpServerAssets(id)
		if err := app.saveJumpBookmark(tree, tree.rows[0].bookmark); err == nil {
			t.Error("stale editor accepted")
		}
	})
}

func TestJumpServerParallelPromptsAndAmbiguousAssets(t *testing.T) {
	app := newUnlockedTestApp(t)
	for _, login := range []string{"ops", "audit"} {
		h := store.Host{Name: "gateway", Username: login, Address: "jump.example", Port: 2222, IsJumpServer: true, AuthType: store.AuthInteractive}
		if _, err := testCredentialWriter(t, app).CreateHost(&h); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.loadHosts(); err != nil {
		t.Fatal(err)
	}
	start := func(tree *jumpServerTree) <-chan []string {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		req := &jumpServerLoad{hostID: tree.host.ID, cancel: cancel}
		tree.load = req
		tree.expanded = true
		tree.assets = []sshproxy.JumpServerAsset{
			{Name: "web", Address: "10.0.0.9", Group: "East"},
			{Name: "web", Address: "10.0.0.9", Group: "West"},
		}
		tree.rebuildRows()
		if _, unique := tree.matchTarget("web"); unique || len(tree.rows) != 2 || tree.rows[0].label == tree.rows[1].label {
			t.Fatal("same address across organizations must not silently select a target")
		}
		challenge := sshproxy.AuthChallenge{HostName: tree.host.Name, User: tree.host.Username, Endpoint: "jump.example:2222", Questions: []string{"OTP"}, Echo: []bool{false}}
		answer := make(chan []string, 1)
		go func() {
			result, _ := app.waitForAuthDialog(ctx, 0, 0, &authChallengeDialog{load: req, challenge: challenge})
			answer <- result
		}()
		waitForDrawer(t, app, "prompt queued", func() bool {
			return len(app.jumpAuthQueue) > 0 && app.jumpAuthQueue[len(app.jumpAuthQueue)-1].load == req
		})
		return answer
	}
	first := start(app.jumpServers[app.hosts[1].ID])
	view := ui.NewTester(app.View, 960, 640)
	view.Type("12")
	second := start(app.jumpServers[app.hosts[0].ID])
	view.Frame()
	if !view.HasText("ops@jump.example") {
		t.Fatal("later challenge replaced active user")
	}
	view.Type("34")
	view.Key(0, ui.KeyEnter)
	select {
	case answers := <-first:
		if len(answers) != 1 || answers[0] != "1234" {
			t.Fatal("incomplete OTP")
		}
	case <-time.After(time.Second):
		t.Fatal("wrong dialog submitted")
	}
	view.Frame()
	if !view.HasText("audit@jump.example") {
		t.Fatal("next challenge did not advance")
	}
	app.runUI(func() { app.LockVault("") })
	select {
	case answers := <-second:
		if answers != nil || len(app.jumpAuthQueue) != 0 {
			t.Fatal("lock retained a pending prompt")
		}
	case <-time.After(time.Second):
		t.Fatal("lock did not dismiss prompt")
	}
}

func TestJumpServerSearchIncludesOffscreenAssets(t *testing.T) {
	app := newUnlockedTestApp(t)
	h := store.Host{ID: 7, Name: "gateway", Address: "jump.example", Username: "ops", Port: 2222, IsJumpServer: true, IsBastion: true, AuthType: store.AuthInteractive}
	app.hosts = []store.Host{h}
	app.syncJumpServers([]store.JumpServerBookmark{
		{BastionID: h.ID, Address: "db-001", Manual: true, Alias: "audit"},
		{BastionID: h.ID, Address: "10.0.0.1", Manual: true, Alias: "viewer", Favorite: true},
	})
	tree := app.jumpServers[h.ID]
	tree.expanded, tree.loaded = true, true
	for i := 1; i <= 200; i++ {
		tree.assets = append(tree.assets, sshproxy.JumpServerAsset{Name: fmt.Sprintf("db-%03d", i), Address: fmt.Sprintf("10.0.0.%d", i), Group: "db"})
	}
	tree.rebuildRows()
	view := ui.NewTester(app.View, 960, 640)
	view.Frame()
	if !view.HasText("db-002") || !view.HasText("viewer") || !view.HasText("audit") {
		t.Fatalf("lost visible assets or a manual alias: %v", view.Texts())
	}
	clickNavigation(t, view, "搜索主机")
	view.Type("DB-200")
	view.Frame()
	if !view.HasText("db-200") || view.HasText("db-002") {
		t.Fatalf("offscreen match: %v", view.Texts())
	}
}
