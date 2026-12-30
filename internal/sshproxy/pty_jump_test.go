package sshproxy

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"ssh-guard/internal/store"

	"golang.org/x/crypto/ssh"
)

func pooledPTYConfig(t *testing.T, server *mockSSHServer) BridgeConfig {
	t.Helper()
	st, vault, target, _ := newTestStoreVaultHost(t, "fixture", false)
	bastion := *target
	bastion.Name, bastion.Address = "shared-jump", "jump.example"
	var err error
	bastion.ID, err = testCredentialWriter(t, st, vault).CreateHost(&bastion)
	if err != nil {
		t.Fatal(err)
	}
	trustFixtureHost(t, st, &bastion, server.hostPubKey)
	target.RouteMode = store.RoutePTYJump
	target.JumpIDs = []int64{bastion.ID}
	target.PTYJumpConfig = "{}"
	pool := NewJumpPool(time.Minute)
	t.Cleanup(pool.DrainAll)
	return BridgeConfig{Store: st, Vault: vault, Host: target, JumpPool: pool, DialConn: server.dial}
}

func TestPooledPTYReleaseWhileSiblingStaysConnected(t *testing.T) {
	cfg := pooledPTYConfig(t, newMockSSHServer(t, "fixture", ""))
	cfg.Host.KeepAliveSeconds = 30
	first, err := DialSession(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := DialSession(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if second.client != first.client {
		t.Fatal("PTY sessions did not share the jump")
	}
	closed := weak.Make(second)
	_ = second.Close()
	// Track only this session, independent of unrelated runtime goroutines.
	deadline := time.Now().Add(2 * time.Second)
	for {
		runtime.GC()
		if closed.Value() == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("closed PTY session retained while its sibling uses the jump")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := first.Write([]byte("alive")); err != nil {
		t.Fatalf("sibling was disconnected: %v", err)
	}
}

func TestPooledPTYSetupCancellation(t *testing.T) {
	server := newMockSSHServer(t, "fixture", "")
	cfg := pooledPTYConfig(t, server)
	pending := make(chan ssh.NewChannel, 1)
	var opened atomic.Bool
	server.interceptSession = func(ch ssh.NewChannel) bool {
		if !opened.Swap(true) {
			return false // The first channel is a working sibling.
		}
		pending <- ch
		return true
	}
	first, err := DialSession(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	for _, stage := range []string{"open", "pty-req", "shell"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			result := make(chan error, 1)
			go func() {
				live, err := DialSession(ctx, cfg)
				if live != nil {
					_ = live.Close()
				}
				result <- err
			}()
			var next ssh.NewChannel
			select {
			case next = <-pending:
			case <-ctx.Done():
				t.Fatal("second channel never opened")
			}
			var requests <-chan *ssh.Request
			if stage != "open" {
				requests = acceptUntilPTYRequest(t, next, stage)
			}
			// Let the shell request hit its deadline, explicitly cancel the other two.
			if stage != "shell" {
				cancel()
			}
			select {
			case err := <-result:
				if ctx.Err() == nil || !errors.Is(err, ctx.Err()) {
					t.Fatalf("got %v, want %v", err, ctx.Err())
				}
			case <-time.After(2 * time.Second):
				t.Fatal("dial waited for a stalled server after cancellation")
			}
			if stage == "open" {
				// A late acknowledgement must only result in channel close.
				requests = acceptUntilPTYRequest(t, next, "")
			}
			select {
			case req := <-requests:
				if req != nil {
					t.Fatalf("request %q sent after cancellation", req.Type)
				}
			case <-time.After(time.Second):
				t.Fatal("canceled PTY channel still open")
			}
			if _, err := first.Write([]byte("alive")); err != nil {
				t.Fatalf("sibling was disconnected: %v", err)
			}
		})
	}
}

func TestPooledPTYCloseInterruptsBlockedInput(t *testing.T) {
	server := newMockSSHServer(t, "fixture", "")
	// The server acknowledges the PTY but never reads its input window.
	server.shellHandler = func(ssh.Channel) {}
	cfg := pooledPTYConfig(t, server)
	first, err := DialSession(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := DialSession(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer cfg.JumpPool.DrainAll()
	written := make(chan error, 1)
	go func() {
		_, err := second.Write(make([]byte, 3<<20))
		written <- err
	}()
	deadline := time.Now().Add(2 * time.Second)
	for second.writeMu.TryLock() {
		second.writeMu.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("input did not block")
		}
		time.Sleep(time.Millisecond)
	}
	go second.Close()
	select {
	case <-second.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("closing a shared PTY waited for the blocked input writer")
	}
	if err := <-written; err == nil {
		t.Fatal("stalled input unexpectedly completed")
	}
	if _, err := first.Write([]byte("alive")); err != nil {
		t.Fatalf("closing a blocked pane disconnected its sibling: %v", err)
	}
}

func acceptUntilPTYRequest(t *testing.T, next ssh.NewChannel, stage string) <-chan *ssh.Request {
	t.Helper()
	ch, requests, err := next.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ch.Close() })
	for stage != "" {
		select {
		case req := <-requests:
			if req == nil {
				t.Fatalf("channel closed before %s", stage)
			}
			if req.Type == stage {
				return requests
			}
			_ = req.Reply(true, nil)
		case <-time.After(time.Second):
			t.Fatalf("did not reach %s", stage)
		}
	}
	return requests
}

func TestGenerateTOTPRFC6238Vector(t *testing.T) {
	// RFC 6238 SHA-1 test secret "12345678901234567890" in Base32 is GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ.
	code, err := GenerateTOTP([]byte("GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"), time.Unix(59, 0))
	if err != nil {
		t.Fatalf("GenerateTOTP: %v", err)
	}
	if string(code) != "287082" {
		t.Fatalf("expected RFC 6238 TOTP 287082, got %q", string(code))
	}
}

func TestPTYJumpAutoLoginProtectsCastAndActivatesGuard(t *testing.T) {
	st, vault, target, _ := newTestStoreVaultHost(t, "bastion-pass", true)
	recDir := t.TempDir()

	// Bastion host with AllowTcpForwarding disabled (no direct-tcpip handler).
	bastion := *target
	bastion.Name, bastion.Address = "jumpserver", "js.example"
	var err error
	bastion.ID, err = testCredentialWriter(t, st, vault).CreateHost(&bastion)
	if err != nil {
		t.Fatal(err)
	}

	const secondPass = "SUPER-SECRET-2ND-PASS"
	const totpSecret = "JBSWY3DPEHPK3PXP"
	encSec, err := vault.EncryptSecret([]byte(secondPass))
	if err != nil {
		t.Fatal(err)
	}
	encTOTP, err := vault.EncryptSecret([]byte(totpSecret))
	if err != nil {
		t.Fatal(err)
	}

	ptyCfg := PTYJumpConfig{
		Template:          PTYTemplateJumpServerDirect,
		TargetPromptRegex: `deploy@prod:~\$`,
		StepTimeoutSec:    5,
		Steps: []PTYJumpStep{
			{Expect: `Opt>`, SendKind: PTYSendTargetHost},
			{Expect: `Password:`, SendKind: PTYSendSecret},
			{Expect: `OTP:`, SendKind: PTYSendTOTP},
		},
	}
	rawCfg, _ := json.Marshal(ptyCfg)

	target.RouteMode = store.RoutePTYJump
	target.JumpIDs = []int64{bastion.ID}
	target.PTYJumpConfig = string(rawCfg)
	target.EncPTYSecretDEK, target.EncPTYSecretData = encSec.EncDEK, encSec.EncSecret
	target.EncPTYTOTPDEK, target.EncPTYTOTPData = encTOTP.EncDEK, encTOTP.EncSecret
	if err := testCredentialWriter(t, st, vault).UpdateHost(target); err != nil {
		t.Fatal(err)
	}

	bastionSrv := newMockSSHServer(t, "bastion-pass", "")
	trustFixtureHost(t, st, &bastion, bastionSrv.hostPubKey)

	postLoginReady := make(chan struct{})
	bastionSrv.shellHandler = func(ch ssh.Channel) {
		r := bufio.NewReader(ch)
		_, _ = ch.Write([]byte("Welcome to JumpServer\r\nOpt> "))
		line1, _ := r.ReadString('\r')
		if strings.TrimSpace(line1) != target.Address {
			return
		}
		_, _ = ch.Write([]byte("Password: "))
		line2, _ := r.ReadString('\r')
		// Deliberately echo back secret to verify .cast recording stays paused!
		_, _ = ch.Write([]byte(line2))
		if strings.TrimSpace(line2) != secondPass {
			return
		}
		_, _ = ch.Write([]byte("OTP: "))
		line3, _ := r.ReadString('\r')
		if len(strings.TrimSpace(line3)) != 6 {
			return
		}
		// A login echo and the matching prompt can share one read.
		_, _ = ch.Write([]byte("LOGIN-FINAL:" + line3 + "deploy@prod:~$ "))
		<-postLoginReady
		_, _ = ch.Write([]byte("POST-LOGIN-VISIBLE-OUTPUT\r\n"))
		_, _ = ioCopyDiscard(ch)
	}

	autoDone := make(chan string, 4)
	guardBlocked := make(chan string, 1)
	live, err := DialSession(context.Background(), BridgeConfig{
		Host:          target,
		Store:         st,
		Vault:         vault,
		RecordingsDir: recDir,
		DialConn:      bastionSrv.dial,
		OnStatus: func(msg string) {
			if strings.Contains(msg, "自动登录完成") {
				autoDone <- msg
			}
		},
		OnGuardBlock: func(ruleName, _ string) {
			guardBlocked <- ruleName
		},
	})
	if err != nil {
		t.Fatalf("DialSession pty_jump failed: %v", err)
	}
	if !live.IsPTYJump() {
		t.Fatalf("expected IsPTYJump() == true")
	}

	// Drain session output in background so memStream never blocks.
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := live.Read(buf); err != nil {
				return
			}
		}
	}()

	select {
	case <-autoDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for PTY auto-login completion")
	}

	if !live.RecordingAvailable() || !live.guardActive.Load() {
		t.Fatal("PTY login was reported complete before capture and guard were active")
	}
	close(postLoginReady)
	time.Sleep(100 * time.Millisecond)

	// CommandGuard must now be active on the target shell.
	if _, err := live.Write([]byte("rm -rf /\n")); err != nil {
		t.Fatalf("Write blocked cmd: %v", err)
	}
	select {
	case <-guardBlocked:
	case <-time.After(time.Second):
		t.Fatal("CommandGuard did not activate after PTY auto-login")
	}

	_ = live.Close()

	// Verify .cast file has POST-LOGIN-VISIBLE-OUTPUT and ZERO secret bytes.
	entries, err := os.ReadDir(recDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("expected .cast recording in %s, err=%v", recDir, err)
	}
	rec, err := st.GetRecording(live.SessionID())
	if err != nil {
		t.Fatal(err)
	}
	cast, err := OpenRecordingReader(*rec, vault)
	if err != nil {
		t.Fatal(err)
	}
	castText := readCastOutput(t, cast)
	if strings.Contains(castText, secondPass) || strings.Contains(castText, "LOGIN-FINAL:") {
		t.Fatal("recording included PTY login output")
	}
	if !strings.Contains(castText, "POST-LOGIN-VISIBLE-OUTPUT") {
		t.Fatalf(".cast recording missing post-login output: %s", castText)
	}
}

func TestPTYJumpTimeoutFallsBackToManualTakeover(t *testing.T) {
	st, vault, target, _ := newTestStoreVaultHost(t, "bastion-pass", true)
	bastion := *target
	bastion.Name, bastion.Address = "slow-bastion", "slow.example"
	var err error
	bastion.ID, err = testCredentialWriter(t, st, vault).CreateHost(&bastion)
	if err != nil {
		t.Fatal(err)
	}

	ptyCfg := PTYJumpConfig{
		Template:          PTYTemplateCustom,
		TargetPromptRegex: `NEVER-MATCH`,
		StepTimeoutSec:    1,
		Steps: []PTYJumpStep{
			{Expect: `UNEXPECTED-PROMPT`, SendKind: PTYSendTargetHost},
		},
	}
	rawCfg, _ := json.Marshal(ptyCfg)
	target.RouteMode = store.RoutePTYJump
	target.JumpIDs = []int64{bastion.ID}
	target.PTYJumpConfig = string(rawCfg)
	if err := testCredentialWriter(t, st, vault).UpdateHost(target); err != nil {
		t.Fatal(err)
	}

	bastionSrv := newMockSSHServer(t, "bastion-pass", "")
	trustFixtureHost(t, st, &bastion, bastionSrv.hostPubKey)
	bastionSrv.shellHandler = func(ch ssh.Channel) {
		_, _ = ch.Write([]byte("Different menu prompt > "))
		_, _ = ioCopyDiscard(ch)
	}

	fallbackCh := make(chan string, 1)
	live, err := DialSession(context.Background(), BridgeConfig{
		Host:     target,
		Store:    st,
		Vault:    vault,
		DialConn: bastionSrv.dial,
		OnStatus: func(msg string) {
			if strings.Contains(msg, "人工接管") {
				fallbackCh <- msg
			}
		},
	})
	if err != nil {
		t.Fatalf("DialSession pty_jump failed: %v", err)
	}
	defer live.Close()

	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := live.Read(buf); err != nil {
				return
			}
		}
	}()

	select {
	case <-fallbackCh:
	case <-time.After(3 * time.Second):
		t.Fatal("expected timeout fallback to manual takeover")
	}
}

func TestPTYJumpV4TUIAndManualTakeover(t *testing.T) {
	t.Run("jumpserver v4 TUI switches to text mode and matches ANSI status-bar prompt", func(t *testing.T) {
		st, vault, target, _ := newTestStoreVaultHost(t, "bastion-pass", true)
		bastion := *target
		bastion.Name, bastion.Address = "blj", "blj.example"
		var err error
		bastion.ID, err = testCredentialWriter(t, st, vault).CreateHost(&bastion)
		if err != nil {
			t.Fatal(err)
		}

		ptyCfg := DefaultPTYJumpConfig(PTYTemplateJumpServerV4TUI)
		ptyCfg.StepTimeoutSec = 5
		rawCfg, _ := json.Marshal(ptyCfg)

		target.RouteMode = store.RoutePTYJump
		target.JumpIDs = []int64{bastion.ID}
		target.PTYJumpConfig = string(rawCfg)
		if err := testCredentialWriter(t, st, vault).UpdateHost(target); err != nil {
			t.Fatal(err)
		}

		bastionSrv := newMockSSHServer(t, "bastion-pass", "")
		trustFixtureHost(t, st, &bastion, bastionSrv.hostPubKey)
		bastionSrv.shellHandler = func(ch ssh.Channel) {
			r := bufio.NewReader(ch)
			// Simulate JumpServer v4 full-screen TUI frame.
			_, _ = ch.Write([]byte("\x1b[?1049h\x1b[H我的资产 | JumpServer 开源堡垒机\r\n/:搜索 · enter:连接 · t:纯文本模式"))
			b, err := r.ReadByte()
			if err != nil || b != 't' {
				return
			}
			_, _ = ch.Write([]byte("\r\nOpt> "))
			line, _ := r.ReadString('\r')
			if strings.TrimSpace(line) != "/"+target.Address {
				return
			}
			_, _ = ch.Write([]byte("\r\n1 | root | root\r\nAccount> "))
			accLine, _ := r.ReadString('\r')
			if strings.TrimSpace(accLine) != "1" {
				return
			}
			// Simulate target shell prompt followed by JumpServer v4 bottom status bar ANSI codes.
			_, _ = ch.Write([]byte("\r\n\x1b]0;root@target:~\x07(base) [root@target ~]# \x1b[?6l\x1b[1;41r\x1b[42;1H\x1b[2K\x1b[43;1H\x1b[2Kctrl+b:会话窗口(1/9) ssh://root@target\x1b[1;41r\x1b[?25h"))
			_, _ = ioCopyDiscard(ch)
		}

		autoDone := make(chan string, 2)
		live, err := DialSession(context.Background(), BridgeConfig{
			Host:     target,
			Store:    st,
			Vault:    vault,
			DialConn: bastionSrv.dial,
			OnStatus: func(msg string) {
				if strings.Contains(msg, "自动登录完成") {
					autoDone <- msg
				}
			},
		})
		if err != nil {
			t.Fatalf("DialSession v4 TUI failed: %v", err)
		}
		defer live.Close()

		go func() {
			buf := make([]byte, 4096)
			for {
				if _, err := live.Read(buf); err != nil {
					return
				}
			}
		}()

		select {
		case <-autoDone:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for JumpServer v4 TUI auto-login completion")
		}
	})

	t.Run("user keystroke immediately takes over during auto-login", func(t *testing.T) {
		st, vault, target, _ := newTestStoreVaultHost(t, "bastion-pass", true)
		bastion := *target
		bastion.Name, bastion.Address = "blj2", "blj2.example"
		var err error
		bastion.ID, err = testCredentialWriter(t, st, vault).CreateHost(&bastion)
		if err != nil {
			t.Fatal(err)
		}

		ptyCfg := PTYJumpConfig{
			Template:       PTYTemplateCustom,
			StepTimeoutSec: 30,
			Steps:          []PTYJumpStep{{Expect: `NEVER_MATCH`, SendKind: PTYSendTargetHost}},
		}
		rawCfg, _ := json.Marshal(ptyCfg)
		target.RouteMode = store.RoutePTYJump
		target.JumpIDs = []int64{bastion.ID}
		target.PTYJumpConfig = string(rawCfg)
		if err := testCredentialWriter(t, st, vault).UpdateHost(target); err != nil {
			t.Fatal(err)
		}

		bastionSrv := newMockSSHServer(t, "bastion-pass", "")
		trustFixtureHost(t, st, &bastion, bastionSrv.hostPubKey)
		gotUserInput := make(chan byte, 1)
		bastionSrv.shellHandler = func(ch ssh.Channel) {
			_, _ = ch.Write([]byte("TUI waiting..."))
			buf := make([]byte, 16)
			if n, err := ch.Read(buf); err == nil && n > 0 {
				gotUserInput <- buf[0]
			}
			_, _ = ioCopyDiscard(ch)
		}

		manualCh := make(chan string, 1)
		live, err := DialSession(context.Background(), BridgeConfig{
			Host:     target,
			Store:    st,
			Vault:    vault,
			DialConn: bastionSrv.dial,
			OnStatus: func(msg string) {
				if strings.Contains(msg, "人工操作") {
					manualCh <- msg
				}
			},
		})
		if err != nil {
			t.Fatalf("DialSession failed: %v", err)
		}
		defer live.Close()

		go func() {
			buf := make([]byte, 4096)
			for {
				if _, err := live.Read(buf); err != nil {
					return
				}
			}
		}()

		if _, err := live.Write([]byte("j")); err != nil {
			t.Fatalf("manual Write failed: %v", err)
		}
		select {
		case b := <-gotUserInput:
			if b != 'j' {
				t.Fatalf("expected 'j', got %q", b)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("user input was not forwarded to remote stdin")
		}
		select {
		case <-manualCh:
		case <-time.After(2 * time.Second):
			t.Fatal("expected immediate manual takeover status without waiting for 30s timeout")
		}
	})
}

func ioCopyDiscard(ch ssh.Channel) (int64, error) {
	buf := make([]byte, 1024)
	var total int64
	for {
		n, err := ch.Read(buf)
		total += int64(n)
		if err != nil {
			return total, err
		}
	}
}
