package sshproxy

import (
	"bufio"
	"context"
	"errors"
	"io"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func jumpServerFixture(t *testing.T) (*mockSSHServer, BridgeConfig) {
	t.Helper()
	st, vault, h, _ := newTestStoreVaultHost(t, "fixture", true)
	h.IsJumpServer = true
	h.ForwardAgent = true
	h.KeepAliveSeconds = 30
	h.RecordingDisabled = true
	if err := testCredentialWriter(t, st, vault).UpdateHost(h); err != nil {
		t.Fatal(err)
	}
	hosts, err := st.ListHosts()
	if err != nil {
		t.Fatal(err)
	}
	pool := NewJumpPool(time.Minute)
	t.Cleanup(pool.DrainAll)
	server := newMockSSHServer(t, "fixture", "")
	return server, BridgeConfig{Store: st, Vault: vault, Host: &hosts[0], DialConn: server.dial, JumpPool: pool}
}

func TestJumpServerDiscoverAndLogin(t *testing.T) {
	server, cfg := jumpServerFixture(t)
	var channels, handshakes atomic.Int32
	server.cfg.AuthLogCallback = func(_ ssh.ConnMetadata, _ string, err error) {
		if err == nil {
			handshakes.Add(1)
		}
	}
	server.shellHandler = func(ch ssh.Channel) {
		defer ch.Close()
		input := bufio.NewReader(ch)
		step := func(out, want string) bool {
			if _, err := io.WriteString(ch, out); err != nil {
				return false
			}
			raw := make([]byte, len(want))
			if _, err := io.ReadFull(input, raw); err != nil || string(raw) != want {
				return false
			}
			return true
		}
		if channels.Add(1) == 1 {
			if !step("\x1b[?1049hJumpServer  t:纯文本模式", "t") || !step("\x1b[?1049l\r\nOpt> ", "p\r") {
				return
			}
			if !step("\x1b[2J\x1b[H\x1b[32m ID | 名称 | 地址 | 组织 | 备注 \x1b[0m\r\n----+-----+-----+------+------\r\n1 | db | 10.0.0.8 | 生产 | 备注\r\n页码：1，每页行数：1，总页数：2，总数量：2\r\n[Host]> ", "n\r") {
				return
			}
			io.WriteString(ch, "ID | NAME | ADDRESS | ORGANIZATION\r\n1 | web | 10.0.0.9 | QA\r\nPage: 2, Count: 1, Total Page: 2, Total Count: 2\r\n[Host]> ")
		} else {
			if !step("Welcome\r\nOpt> ", "p\r") {
				return
			}
			if !step("Number | NAME | ADDRESS\n1 | web | 10.0.0.9\nSearch tip: / + IP    1-1 / 3\nAsset> ", "//10.0.0.8\r") {
				return
			}
			if !step("Number | NAME | ADDRESS\r\n1 | db-old | 10.0.0.81\r\n2 | db | 10.0.0.8\r\nAsset> ", "2\r") {
				return
			}
			if !step("ID | Protocol\n1 | database\n2 | SSH\nID> ", "2\r") {
				return
			}
			if !step("ID | 名称 | 用户名\r\n2 | 运维 | ops\r\n7 | 只读 | viewer\r\nID> ", "7\r") {
				return
			}
			io.WriteString(ch, "\r\nviewer@db:~$ ")
		}
		_, _ = io.Copy(io.Discard, input)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var trust *HostKeyUntrustedError
	if _, err := ListJumpServerAssets(ctx, cfg); !errors.As(err, &trust) || trust.Endpoint.ID != cfg.Host.ID || channels.Load() != 0 {
		t.Fatalf("expected TOFU before menu: %v", err)
	}
	trustFixtureHost(t, cfg.Store, cfg.Host, server.hostPubKey)
	assets, err := ListJumpServerAssets(ctx, cfg)
	expected := []JumpServerAsset{{Name: "db", Address: "10.0.0.8", Group: "生产"}, {Name: "web", Address: "10.0.0.9", Group: "QA"}}
	if err != nil || !reflect.DeepEqual(assets, expected) {
		t.Fatalf("assets: %+v (%v)", assets, err)
	}
	target, err := JumpServerAssetHost(*cfg.Host, assets[0])
	if err != nil {
		t.Fatal(err)
	}
	if target.ID != 0 || target.EncSecretData != "" || target.ForwardAgent || !target.RecordingDisabled || !target.GuardEnabled || target.KeepAliveSeconds != 30 {
		t.Fatal("asset settings didn't match bastion policy")
	}
	target.Name = "my db"
	if a, ok := JumpServerAssetForHost(target, *cfg.Host); !ok || a != assets[0] {
		t.Fatal("alias replaced the identity")
	}
	cfg.Host = &target
	cfg.InitialCols, cfg.InitialRows = 44, 12
	choosing, selected := make(chan struct{}), make(chan struct{})
	cfg.OnChooseJumpServerAccount = func(ctx context.Context, names []string) (int, error) {
		if len(names) != 2 || !strings.Contains(names[1], "viewer") {
			return -1, errors.New("wrong choices")
		}
		close(choosing)
		select {
		case <-ctx.Done():
			return -1, ctx.Err()
		case <-selected:
			return 1, nil
		}
	}
	finished := make(chan string, 1)
	cfg.OnStatus = func(s string) {
		if strings.Contains(s, "自动登录完成") || strings.Contains(s, "未完成") {
			finished <- s
		}
	}
	live, err := DialSession(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	select {
	case <-choosing:
	case <-ctx.Done():
		t.Fatal("missing account picker")
	}
	if err := live.ResizePixels(49, 20, 8, 16); err != nil {
		t.Fatal(err)
	}
	server.mu.Lock()
	resizedEarly := len(server.resizeEvents) > 0
	server.mu.Unlock()
	if resizedEarly {
		t.Fatal("terminal resized during account choice")
	}
	close(selected)
	select {
	case <-ctx.Done():
		t.Fatal("timed out selecting asset or account")
	case status := <-finished:
		if !live.ptyTargetReady.Load() || !live.guardActive.Load() {
			t.Fatalf("expected target prompt, got %s", status)
		}
	}
	if handshakes.Load() != 1 || channels.Load() != 2 {
		t.Fatal("expected one authenticated transport and two PTYs")
	}
	output := make([]byte, 4096)
	n, err := live.Read(output)
	if err != nil || string(output[:n]) != "\r\nviewer@db:~$ " {
		t.Fatalf("expected target output only: %q (%v)", output[:n], err)
	}
	for {
		server.mu.Lock()
		restored := len(server.resizeEvents) == 1 && server.resizeEvents[0] == [2]int{49, 20}
		server.mu.Unlock()
		if restored {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("latest pane size not restored after login")
		}
		time.Sleep(time.Millisecond)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if server.agentFwdRequested {
		t.Fatal("agent forwarded during inventory or asset login")
	}
}

func TestJumpServerManualTakeoverShowsCurrentMenu(t *testing.T) {
	server, cfg := jumpServerFixture(t)
	trustFixtureHost(t, cfg.Store, cfg.Host, server.hostPubKey)
	target, err := JumpServerAssetHost(*cfg.Host, JumpServerAsset{Address: "db"})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Host = &target
	const selection = "ID | Name | Address\r\n1 | db | 10.0.0.7\r\n2 | db | 10.0.0.9\r\n[Host]> "
	server.shellHandler = func(ch ssh.Channel) {
		io.WriteString(ch, "Opt> ")
		reader := bufio.NewReader(ch)
		if line, _ := reader.ReadString('\r'); line != "p\r" {
			return
		}
		io.WriteString(ch, selection)
		line, _ := reader.ReadString('\r')
		io.WriteString(ch, "received:"+line)
	}
	manual := make(chan struct{}, 1)
	cfg.OnStatus = func(s string) {
		if strings.Contains(s, "人工接管") {
			manual <- struct{}{}
		}
	}
	live, err := DialSession(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	select {
	case <-manual:
	case <-time.After(3 * time.Second):
		t.Fatal("missing manual takeover")
	}
	output := make([]byte, 4096)
	n, err := live.Read(output)
	if err != nil || !strings.HasPrefix(string(output[:n]), selection) || !strings.Contains(string(output[:n]), "人工接管") || live.ptyTargetReady.Load() {
		t.Fatalf("missing current menu: %q (%v)", output[:n], err)
	}
	if _, err := live.Write([]byte("2\r")); err != nil {
		t.Fatal(err)
	}
	n, err = live.Read(output)
	if err != nil || string(output[:n]) != "received:2\r" {
		t.Fatalf("manual selection lost: %q (%v)", output[:n], err)
	}
}

func TestJumpServerCancelAndIdentityChange(t *testing.T) {
	server, cfg := jumpServerFixture(t)
	trustFixtureHost(t, cfg.Store, cfg.Host, server.hostPubKey)
	started := make(chan struct{})
	done := make(chan error, 1)
	server.shellHandler = func(ch ssh.Channel) {
		close(started)
		io.WriteString(ch, "unexpected prompt\r\n$ ")
		_, err := bufio.NewReader(ch).ReadByte()
		done <- err
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := ListJumpServerAssets(ctx, cfg)
		result <- err
	}()
	select {
	case <-started:
		cancel()
	case <-ctx.Done():
		t.Fatal("missing PTY")
	}
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected cancellation: %v", err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("sent input to unknown menu")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled channel left open")
	}

	target, err := JumpServerAssetHost(*cfg.Host, JumpServerAsset{Address: "db"})
	if err != nil {
		t.Fatal(err)
	}
	h, err := cfg.Store.GetHost(cfg.Host.ID)
	if err != nil {
		t.Fatal(err)
	}
	h.Username = "changed"
	if _, ok := JumpServerAssetForHost(target, *h); ok {
		t.Fatal("old session matched updated identity")
	}
	if err := testCredentialWriter(t, cfg.Store, cfg.Vault).UpdateHost(h); err != nil {
		t.Fatal(err)
	}
	if _, err := ListJumpServerAssets(t.Context(), cfg); err == nil {
		t.Fatal("stale inventory allowed")
	}
	cfg.Host = &target
	if _, err := DialSession(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), "重新选择") {
		t.Fatalf("stale login: %v", err)
	}
}

func TestJumpServerMenu(t *testing.T) {
	var out strings.Builder
	menu := func(frames ...string) jumpServerMenu {
		out.Reset()
		chunks := make(chan []byte, len(frames))
		for _, frame := range frames {
			chunks <- []byte(frame)
		}
		close(chunks)
		return jumpServerMenu{ctx: t.Context(), write: out.Write, chunks: chunks, timeout: time.Second}
	}
	assets, err := menu("t:Plain te", "xt mode", "\x1b[3", "2mOpt", "> ", "ID   NAME  ADDRESS\r\n1  db  10.0.0.8\r\nPage 1/2\r\n[Host]> ", "ID | Name | Address\n1 | db | 10.0.0.8\nPage 2/2\n[Host]>").listAssets()
	if err != nil || len(assets) != 1 || out.String() != "tp\rn\r" {
		t.Fatalf("split and duplicate rows: %+v, %q, %v", assets, out.String(), err)
	}
	if assets, err := menu("Opt>", "没有资产\n[Host]>").listAssets(); err != nil || len(assets) > 0 {
		t.Fatalf("no assets: %v %v", assets, err)
	}
	for _, invalid := range []string{"unexpected\nOpt>", "ID | Name | Address\n1 | tr...ed | 10.1.1.1\nOpt>", "ID | Name | Address\n1 | db | 10.0.0.8\nPage 1/99999\nOpt>", strings.Repeat("x", maxMenuBytes+1)} {
		if _, err := menu("Opt>", invalid).listAssets(); err == nil || out.String() != "p\r" {
			t.Fatal("bad menu accepted")
		}
	}
	stalled := jumpServerMenu{ctx: t.Context(), chunks: make(chan []byte), timeout: time.Millisecond}
	if err := stalled.enter(); err == nil {
		t.Fatal("unbounded prompt wait")
	}

	asset := JumpServerAsset{Address: "db"}
	shell := regexp.MustCompile(`\$\s*$`)
	for _, frame := range []string{
		"ID | Name | Address\n1 | db | 10.0.0.8\n2 | db | 10.0.0.9\nOpt>",
		"ID | Name | Address\n1 | db2 | 10.0.0.8\nOpt>",
		"ID | Name | Address\n1 | db | 10.0.0.8\nPage 1/2\nOpt>",
		"ID | Username\n1 | root\n2 | ops\nID>",
		"Account>",
		"ID | Protocol\n1 | mysql\nID>",
	} {
		if err := menu("Opt>", frame).login(asset, false, shell, nil); err == nil || out.String() != "/db\r" {
			t.Fatalf("unexpected selection for %q: %q %v", frame, out.String(), err)
		}
	}
	if err := menu("Opt>", "ID | Name | Address\n3 | db | 10.0.0.8\nOpt>", "$ ").login(asset, true, shell, nil); err != nil || out.String() != "p\r3\r" {
		t.Fatalf("manual name: %q %v", out.String(), err)
	}
	wanted := JumpServerAsset{Name: "db", Address: "10.0.0.8", Group: "prod"}
	otherGroup := "Number | Name | Address | Organization\n3 | db | 10.0.0.8 | QA\nAsset>"
	if err := menu("Opt>", otherGroup).login(wanted, true, shell, nil); err == nil || out.String() != "p\r" {
		t.Fatal("asset in wrong organization selected")
	}
	if err := menu("Opt>").login(JumpServerAsset{Address: "db\r1"}, true, shell, nil); err == nil || out.Len() > 0 {
		t.Fatal("invalid asset wrote input")
	}
}
