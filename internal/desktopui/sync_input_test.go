package desktopui

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"ssh-guard/internal/store"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/transfer"
	"golang.org/x/crypto/ssh"
)

type recordingSSHServer struct {
	server *testSSHServer
	mu     sync.Mutex
	inputs [][]byte
}

func newRecordingSSHServer(t *testing.T, password string) *recordingSSHServer {
	t.Helper()
	srv := newTestSSHServer(t, password)
	return &recordingSSHServer{server: srv}
}

func (r *recordingSSHServer) dial(_ context.Context, _ string) (net.Conn, error) {
	cConn, sConn := newTestConnPair()
	go func() {
		defer sConn.Close()
		_, chans, reqs, err := ssh.NewServerConn(sConn, r.server.cfg)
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
				buf := make([]byte, 1024)
				for {
					n, err := ch.Read(buf)
					if n > 0 {
						cp := make([]byte, n)
						copy(cp, buf[:n])
						r.mu.Lock()
						r.inputs = append(r.inputs, cp)
						r.mu.Unlock()
					}
					if err != nil {
						return
					}
				}
			}()
			go func() {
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

func (r *recordingSSHServer) combined() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var b bytes.Buffer
	for _, chunk := range r.inputs {
		b.Write(chunk)
	}
	return b.String()
}

func TestTerminalInputDuringPaneClose(t *testing.T) {
	app := newUnlockedTestApp(t)
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	pane, err := app.newSSHPane(store.Host{Name: "input"})
	if err != nil {
		t.Fatal(err)
	}
	app.addWorkspaceTab(pane)
	// Terminal.Send queues writes on the terminal's input goroutine.
	for range 512 {
		pane.term.Send([]byte("x"))
	}
	app.LockVault("")

	// A stale write must not extend a later unlock's idle timeout.
	var ticks int
	app.idle.nowFn = func() time.Time {
		ticks++
		return time.Unix(int64(ticks), 0)
	}
	app.idle.Start(nil)
	defer app.idle.Stop()
	app.unlocked = true
	if _, err := pane.conn.Write([]byte("late")); err != io.ErrClosedPipe {
		t.Fatalf("closed terminal accepted late input: %v", err)
	}
	if ticks != 1 {
		t.Fatal("closed terminal reset idle timeout")
	}
}

func TestSyncInputBroadcastAndGuard(t *testing.T) {
	app := newUnlockedTestApp(t)
	if err := terminal.Load(); err != nil {
		t.Fatal(err)
	}
	srvA := newRecordingSSHServer(t, "pass")
	srvB := newRecordingSSHServer(t, "pass")
	srvC := newRecordingSSHServer(t, "pass")

	var mu sync.Mutex
	dialMap := map[string]func(context.Context, string) (net.Conn, error){
		"10.0.0.1:22": srvA.dial,
		"10.0.0.2:22": srvB.dial,
		"10.0.0.3:22": srvC.dial,
	}
	app.dialConnFn = func(ctx context.Context, addr string) (net.Conn, error) {
		mu.Lock()
		fn := dialMap[addr]
		mu.Unlock()
		if fn == nil {
			return nil, io.EOF
		}
		return fn(ctx, addr)
	}

	addHost := func(name, addr string, pub ssh.PublicKey, guard bool) int64 {
		t.Helper()
		app.openAddHostModal()
		app.hostModal.name = name
		app.hostModal.address = addr
		app.hostModal.port = "22"
		app.hostModal.username = "ops"
		app.hostModal.authType = store.AuthPassword
		app.hostModal.password = "pass"
		app.hostModal.guardEnabled = guard
		app.saveHostForm()
		if app.hostOpen {
			t.Fatalf("saveHostForm failed: %s", app.hostModal.errMsg)
		}
		for _, h := range app.hosts {
			if h.Name == name {
				if err := app.store.UpsertKnownHost(&store.KnownHost{
					HostID: h.ID, KeyType: pub.Type(), Fingerprint: ssh.FingerprintSHA256(pub),
					PublicKeyBase64: base64.StdEncoding.EncodeToString(pub.Marshal()),
				}); err != nil {
					t.Fatal(err)
				}
				return h.ID
			}
		}
		t.Fatalf("host %s not found", name)
		return 0
	}

	idA := addHost("srv-a", "10.0.0.1", srvA.server.pubKey, false)
	idB := addHost("srv-b", "10.0.0.2", srvB.server.pubKey, true)
	idC := addHost("srv-c", "10.0.0.3", srvC.server.pubKey, false)

	// Separate workspace tab C should never receive broadcast from A/B.
	app.connectHost(idC)
	waitCond(t, 3*time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		return len(app.tabs) == 1 && app.tabs[0].status == "connected"
	}, "tab C connected")

	app.connectHost(idA)
	waitCond(t, 3*time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		return len(app.tabs) == 2 && app.tabs[1].status == "connected"
	}, "pane A connected")
	paneA := app.activeSessionTab()

	// Single pane cannot toggle sync input.
	if app.canToggleSyncInput() {
		t.Fatal("expected canToggleSyncInput to be false with 1 pane")
	}

	app.splitTerminalPane(paneA, idB, false)
	waitCond(t, 3*time.Second, func() bool {
		app.uiMu.Lock()
		defer app.uiMu.Unlock()
		return len(app.tabs) == 3 && app.activeSessionTab().status == "connected"
	}, "pane B connected")
	paneB := app.activeSessionTab()

	if !app.canToggleSyncInput() {
		t.Fatal("expected canToggleSyncInput to be true with 2 panes")
	}
	app.toggleWorkspaceSyncInput()
	if !app.isSyncInputActive() {
		t.Fatal("expected sync input to be active")
	}

	// Safe command broadcasts to A and B, NOT to C.
	if _, err := paneA.conn.Write([]byte("echo ok\r")); err != nil {
		t.Fatal(err)
	}
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(srvA.combined(), "echo ok") && strings.Contains(srvB.combined(), "echo ok")
	}, "safe command broadcast")
	if strings.Contains(srvC.combined(), "echo ok") {
		t.Fatal("broadcast leaked into unrelated workspace tab C")
	}

	// Multi-line paste preview reports broadcast count.
	d := transfer.TextData("line1\nline2\n")
	if !app.handleTerminalPaste(paneA.id, 0, d) {
		t.Fatal("expected multiline paste intercepted")
	}
	if app.pastePreview == nil || len(app.pastePreview.recipients) != 2 {
		t.Fatalf("expected two live recipients, got %+v", app.pastePreview)
	}
	app.clearPastePreview()
	app.toggleWorkspacePaneZoom()
	if !app.isActivePaneZoomed() || len(app.syncRecipients(paneB)) != 2 {
		t.Fatal("zoom lost a hidden sync recipient")
	}
	app.handleTerminalPaste(paneB.id, 0, d)
	paneA.dialAttempt++
	app.confirmPastePreview()
	paneA.dialAttempt--
	if app.pastePreview != nil || len(app.pendingToasts) == 0 {
		t.Fatal("paste was not invalidated after a recipient changed generation")
	}
	app.toggleWorkspacePaneZoom()

	// High-danger command under sync input is still independently intercepted on guarded pane B.
	if _, err := paneA.conn.Write([]byte("rm -rf /\r")); err != nil {
		t.Fatal(err)
	}
	waitCond(t, 2*time.Second, func() bool {
		return strings.Contains(srvA.combined(), "rm -rf /")
	}, "unguarded pane A received command")
	time.Sleep(150 * time.Millisecond)
	if strings.Contains(srvB.combined(), "rm -rf /") {
		t.Fatal("expected guarded pane B to block 'rm -rf /' even under sync input")
	}

	// Closing pane B auto-disables sync input.
	ws := paneA.workspace
	app.closeTabByID(paneB.id)
	if ws.syncInput.Load() {
		t.Fatal("expected sync input auto-disabled when pane count drops below 2")
	}
}
