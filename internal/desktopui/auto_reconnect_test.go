package desktopui

import (
	"context"
	"encoding/base64"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"golang.org/x/crypto/ssh"
)

func TestAutoReconnectUnexpectedDropAndCancel(t *testing.T) {
	app := newUnlockedTestApp(t)
	app.autoReconnectDelays = []time.Duration{25 * time.Millisecond, 25 * time.Millisecond, 25 * time.Millisecond}
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}

	srv := newTestSSHServer(t, "pass")
	var (
		mu          sync.Mutex
		activeSConn net.Conn
		failNext    atomic.Bool
		dialCount   atomic.Int32
		cleanExit   atomic.Bool
	)
	app.dialConnFn = func(_ context.Context, _ string) (net.Conn, error) {
		n := dialCount.Add(1)
		if failNext.Load() && n == 2 {
			return nil, errors.New("temporary network outage")
		}
		cConn, sConn := newTestConnPair()
		mu.Lock()
		activeSConn = sConn
		mu.Unlock()
		go func() {
			defer sConn.Close()
			_, chans, reqs, err := ssh.NewServerConn(sConn, srv.cfg)
			if err != nil {
				return
			}
			go ssh.DiscardRequests(reqs)
			for nc := range chans {
				if nc.ChannelType() != "session" {
					_ = nc.Reject(ssh.UnknownChannelType, "unsupported")
					continue
				}
				ch, in, err := nc.Accept()
				if err != nil {
					continue
				}
				go func() {
					defer ch.Close()
					for req := range in {
						switch req.Type {
						case "pty-req", "window-change":
							if req.WantReply {
								_ = req.Reply(true, nil)
							}
						case "shell":
							if req.WantReply {
								_ = req.Reply(true, nil)
							}
							if cleanExit.Load() {
								go func() {
									time.Sleep(20 * time.Millisecond)
									_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
									_ = ch.Close()
								}()
							}
						default:
							if req.WantReply {
								_ = req.Reply(false, nil)
							}
						}
					}
				}()
			}
		}()
		return cConn, nil
	}

	app.openAddHostModal()
	app.hostModal.name = "reconnect-box"
	app.hostModal.address = "127.0.0.1"
	app.hostModal.port = "22"
	app.hostModal.username = "ops"
	app.hostModal.authType = store.AuthPassword
	app.hostModal.password = "pass"
	app.saveHostForm()
	hostID := app.hosts[0].ID
	if err := app.store.UpsertKnownHost(&store.KnownHost{
		HostID: hostID, KeyType: srv.pubKey.Type(), Fingerprint: ssh.FingerprintSHA256(srv.pubKey),
		PublicKeyBase64: base64.StdEncoding.EncodeToString(srv.pubKey.Marshal()),
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Unexpected transport drop triggers auto-reconnect (even past 1 transient failure).
	failNext.Store(true)
	app.connectHost(hostID)
	waitCond(t, 3*time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		return len(app.tabs) == 1 && app.tabs[0].status == "connected"
	}, "initial connect")
	tab := app.tabs[0]
	app.runUI(func() {
		tab.remoteFiles = &remoteFilePanel{
			live:  tab.conn.liveSession(),
			batch: &sftpBatchDialog{results: []sshproxy.SFTPBatchResult{{State: sshproxy.BatchUnknown, Detail: "check /srv/log"}}},
		}
		app.fileFocus = true
		app.overlayReturn = tab.remoteFiles
	})

	mu.Lock()
	_ = activeSConn.Close()
	mu.Unlock()

	waitCond(t, 4*time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		return dialCount.Load() >= 3 && tab.status == "connected" && !tab.autoReconnecting
	}, "auto-reconnect after transient failure")
	app.runUI(func() {
		if tab.remoteFiles != nil || app.fileFocus || app.overlayReturn != nil {
			t.Fatal("auto-reconnect retained drawer or focus from the old connection")
		}
		for _, toast := range app.pendingToasts {
			if toast.Description == "check /srv/log" {
				return
			}
		}
		t.Fatal("auto-reconnect dropped a pending transfer warning")
	})

	// 2. Clean exit does NOT trigger auto-reconnect.
	beforeClean := dialCount.Load()
	cleanExit.Store(true)
	app.reconnectTab(tab)
	waitCond(t, 3*time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		return dialCount.Load() > beforeClean && tab.status == "idle"
	}, "clean exit idle")
	time.Sleep(100 * time.Millisecond)
	if dialCount.Load() != beforeClean+1 {
		t.Fatalf("clean exit unexpectedly triggered auto-reconnect: dials=%d want=%d", dialCount.Load(), beforeClean+1)
	}

	// 3. AutoReconnect=false disables retries on abrupt drop.
	cleanExit.Store(false)
	app.termPrefs.AutoReconnect = false
	beforeDisabled := dialCount.Load()
	app.reconnectTab(tab)
	waitCond(t, 3*time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		return tab.status == "connected" && dialCount.Load() == beforeDisabled+1
	}, "reconnect with AutoReconnect=false")
	mu.Lock()
	_ = activeSConn.Close()
	mu.Unlock()
	waitCond(t, 2*time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		return tab.status == "idle"
	}, "idle after drop with AutoReconnect=false")
	time.Sleep(100 * time.Millisecond)
	if dialCount.Load() != beforeDisabled+1 {
		t.Fatalf("AutoReconnect=false still retried: dials=%d", dialCount.Load())
	}

	// 4. Non-retryable error classification.
	if !isNonRetryableDialError(errors.New("ssh: unable to authenticate")) {
		t.Fatal("expected auth error to be non-retryable")
	}
	if !isNonRetryableDialError(context.Canceled) {
		t.Fatal("expected context.Canceled to be non-retryable")
	}
	if isNonRetryableDialError(errors.New("connection reset by peer")) {
		t.Fatal("expected network reset to be retryable")
	}

	// 5. Manual cancel stops pending backoff cleanly.
	app.termPrefs.AutoReconnect = true
	app.autoReconnectDelays = []time.Duration{5 * time.Second}
	app.scheduleAutoReconnect(tab, 1)
	if !tab.autoReconnecting {
		t.Fatal("expected autoReconnecting=true")
	}
	app.cancelAutoReconnectByUser(tab)
	if tab.autoReconnecting || tab.status != "idle" {
		t.Fatalf("expected auto-reconnect canceled cleanly, got reconnecting=%v status=%s", tab.autoReconnecting, tab.status)
	}

	// The cancel button stays available while a retry is dialing.
	dialing := make(chan struct{})
	app.autoReconnectDelays = []time.Duration{time.Millisecond}
	app.dialConnFn = func(ctx context.Context, _ string) (net.Conn, error) {
		close(dialing)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	app.scheduleAutoReconnect(tab, 1)
	select {
	case <-dialing:
	case <-time.After(2 * time.Second):
		t.Fatal("retry dial did not start")
	}
	app.uiMu.Lock()
	done := tab.dialDone
	app.cancelAutoReconnectByUser(tab)
	app.uiMu.Unlock()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancel did not interrupt the in-flight dial")
	}
	if tab.autoReconnecting || tab.status != "idle" || tab.dialCancel != nil {
		t.Fatal("cancel did not restore a reconnectable idle pane")
	}

	// Cancel after attach but before the success callback can acquire the UI lock.
	ready := make(chan struct{})
	release := make(chan struct{})
	app.dialConnFn = func(ctx context.Context, addr string) (net.Conn, error) {
		close(ready)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
			return srv.dial(ctx, addr)
		}
	}
	app.scheduleAutoReconnect(tab, 1)
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("retry after cancellation did not start")
	}
	app.runUI(func() {
		close(release)
		waitCond(t, 2*time.Second, func() bool { return chanReady(tab.dialDone) }, "attached live session")
		live := tab.conn.liveSession()
		if live == nil {
			t.Fatal("retry did not attach a session")
		}
		app.cancelAutoReconnectByUser(tab)
		if tab.conn.liveSession() != nil {
			t.Fatal("canceled retry retained the attached session")
		}
		select {
		case <-live.Done():
		case <-time.After(time.Second):
			t.Fatal("canceled retry did not release the attached session")
		}
	})
	app.runUI(func() {
		if tab.status != "idle" || tab.autoReconnecting {
			t.Fatal("a stale retry result reactivated the pane")
		}
	})
}
