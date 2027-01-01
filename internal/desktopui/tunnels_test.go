package desktopui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/ui"
)

func TestTunnelRetryClassification(t *testing.T) {
	for _, cause := range []error{io.EOF, io.ErrUnexpectedEOF, io.ErrClosedPipe, &net.OpError{Op: "read", Err: context.DeadlineExceeded}} {
		if !retryTunnelDial(fmt.Errorf("ssh: handshake failed: %w", cause)) {
			t.Errorf("network failure stopped reconnects: %v", cause)
		}
	}
	for _, cause := range []error{context.Canceled, store.ErrNotFound, &sshproxy.HostKeyMismatchError{}, &sshproxy.HostKeyUntrustedError{}, errors.New("ssh: handshake failed: unable to authenticate")} {
		if retryTunnelDial(cause) {
			t.Errorf("unexpected retry for %v", cause)
		}
	}
	app := newUnlockedTestApp(t)
	cfg := app.backgroundConfig(&store.Host{ID: 1, Name: "broken", AuthType: store.AuthPrivateKey})
	_, err := sshproxy.DialTransport(t.Context(), cfg)
	if !errors.Is(err, sshproxy.ErrAuthenticationSetup) || retryTunnelDial(err) {
		t.Fatalf("invalid local credentials must stop retries: %v", err)
	}
}

func TestTunnelStopReservesRuleDuringCleanup(t *testing.T) {
	app, _ := connectedFixture(t, newTestSSHServer(t, "fixture"))
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	app.runUI(func() {
		app.dialConnFn = func(ctx context.Context, address string) (net.Conn, error) {
			started <- struct{}{}
			<-ctx.Done()
			<-release
			return nil, ctx.Err()
		}
		app.openTunnelManager()
		app.tunnelManager.kind = store.ForwardDynamic
		app.saveForwardRule(app.tunnelManager.forwardPanel)
	})
	rule := app.tunnelManager.rules[0]
	view := ui.NewTester(app.View, 960, 640)
	view.Frame()
	clickNavigation(t, view, "启动")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("dial never started")
	}
	clickNavigation(t, view, "停止")
	view.Frame()
	if !view.HasText("正在停止…") || view.HasText("启动") || !app.tunnelRunning(rule.ID) {
		t.Fatalf("rule released before cleanup: %v", view.Texts())
	}
	if err := app.startTunnel(rule); err == nil {
		t.Fatal("overlapping tunnel accepted")
	}
	unblock()
	waitForDrawer(t, app, "tunnel teardown", func() bool { return app.tunnels[rule.ID] == nil })
	view.Frame()
	if !view.HasText("启动") || !view.HasText("已停止") {
		t.Fatalf("stopped tunnel is not restartable: %v", view.Texts())
	}
}

func TestTunnelStopClearsOnlyBackgroundAuthentication(t *testing.T) {
	foreground := &authChallengeDialog{load: &jumpServerLoad{}, answers: []string{"foreground"}}
	background := &authChallengeDialog{background: true, result: make(chan []string, 1), answers: []string{"code"}}
	app := &App{jumpAuthQueue: []*authChallengeDialog{background, foreground}}
	app.stopBackgroundWork()
	app.stopBackgroundWork()
	if len(app.jumpAuthQueue) != 1 || app.jumpAuthQueue[0] != foreground || foreground.answers[0] != "foreground" || background.answers[0] != "" {
		t.Fatal("stale answers or unrelated prompts lost")
	}
	select {
	case _, ok := <-background.result:
		if ok {
			t.Fatal("cancelled challenge submitted an answer")
		}
	default:
		t.Fatal("cancelled challenge still waiting")
	}
}

func TestBackgroundTunnelReconnectAndVaultLifetime(t *testing.T) {
	server := newTestSSHServer(t, "fixture")
	app, tab := connectedFixture(t, server)
	connections := make(chan net.Conn, 4)
	app.runUI(func() {
		app.dialConnFn = func(ctx context.Context, addr string) (net.Conn, error) {
			conn, err := server.dial(ctx, addr)
			connections <- conn
			return conn, err
		}
		app.openTunnelManager()
		app.tunnelManager.kind = store.ForwardDynamic
	})
	view := ui.NewTester(app.View, 960, 640)
	view.Frame()
	clickNavigation(t, view, "保存规则")
	view.Frame()
	if len(app.tunnelManager.rules) != 1 || app.tunnelManager.rules[0].AutoStart {
		t.Fatal("new tunnel must be opt-in")
	}
	id := app.tunnelManager.rules[0].ID
	// A foreground listener can be started after a failed background dial.
	// Its actual address and the Stop action must supersede the old error.
	foreground := tab.conn.liveSession()
	address, err := foreground.StartForward(app.tunnelManager.rules[0])
	if err != nil {
		t.Fatal(err)
	}
	failed := &backgroundTunnel{cancel: func() {}}
	failed.status.Store(&tunnelStatus{failure: errors.New("previous failure")})
	app.runUI(func() { app.tunnels = map[int64]*backgroundTunnel{id: failed} })
	view.Frame()
	if !view.HasText("会话内运行 · "+address) || view.HasText("previous failure") || app.startTunnel(app.tunnelManager.rules[0]) == nil {
		t.Fatalf("wrong owner for active session forward: %v", view.Texts())
	}
	clickNavigation(t, view, "停止")
	waitForDrawer(t, app, "stop foreground listener", func() bool {
		_, active := foreground.ActiveForward(id)
		return !active && !app.tunnelManager.busy[id]
	})
	view.Frame()
	assertForwardListenerClosed(t, address)
	if !view.HasText("已停止") || !view.HasText("启动") {
		t.Fatalf("session stop left stale status: %v", view.Texts())
	}
	clickNavigation(t, view, "解锁自启")
	view.Frame()
	clickNavigation(t, view, "启动")
	waitAddress := func() string {
		t.Helper()
		var address string
		waitForDrawer(t, app, "background listener", func() bool {
			if tunnel := app.tunnels[id]; tunnel != nil {
				address = tunnel.status.Load().address
			}
			return address != ""
		})
		return address
	}
	addr := waitAddress()
	view.Frame()
	saveWorkspaceFrame(t, view, "tunnels.png")
	app.runUI(func() { app.closeTabByID(tab.id) })
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatalf("listener ended with terminal: %v", err)
	}
	conn.Close()
	drop := <-connections
	drop.Close()
	select {
	case <-connections:
	case <-time.After(4 * time.Second):
		t.Fatal("tunnel did not reconnect")
	}
	addr = waitAddress()
	app.runUI(func() { app.LockVault("") })
	assertForwardListenerClosed(t, addr)
	app.runUI(func() { app.unlockPass = "test-master-password"; app.submitUnlock() })
	addr = waitAddress()
	app.runUI(func() { app.stopHostTunnels(tab.host.ID) })
	app.awaitTeardowns(2 * time.Second)
	assertForwardListenerClosed(t, addr)
}
