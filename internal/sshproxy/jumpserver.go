package sshproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/store"
)

// KoKo truncates its table columns and switches to compact cards on narrow
// PTYs. Use the same geometry for discovery and subsequent row verification.
const (
	jumpMenuColumns = 320
	jumpMenuRows    = 120
)

// JumpServerAsset carries stable display fields. A KoKo menu ID is local to
// the current page and must never be replayed on a subsequent connection.
type JumpServerAsset struct {
	Name    string `json:"name,omitempty"`
	Address string `json:"address"`
	Group   string `json:"group,omitempty"`
}

type jumpServerTarget struct {
	Asset    JumpServerAsset `json:"asset"`
	Address  string          `json:"address"`
	Port     int             `json:"port"`
	Username string          `json:"username"`
}

func (t *jumpServerTarget) matches(h store.Host) bool {
	return t != nil && h.IsJumpServer && h.RouteMode != store.RoutePTYJump &&
		h.Address == t.Address && h.Port == t.Port && h.Username == t.Username
}

func (a JumpServerAsset) valid() bool {
	if a.Address == "" || strings.HasPrefix(a.Address, "/") {
		return false
	}
	for _, field := range []string{a.Address, a.Name, a.Group} {
		if len(field) > 512 || strings.IndexFunc(field, unicode.IsControl) >= 0 ||
			strings.Contains(field, "...") || strings.Contains(field, "…") {
			return false
		}
	}
	return true
}

// JumpServerAssetHost constructs a temporary PTY destination. The gateway
// owns authentication. Only the reference and non-secret settings travel with it.
func JumpServerAssetHost(bastion store.Host, asset JumpServerAsset) (store.Host, error) {
	if !bastion.IsJumpServer || bastion.ID <= 0 || bastion.RouteMode == store.RoutePTYJump ||
		bastion.RoutePending || bastion.AuthType == store.AuthPending {
		return store.Host{}, errors.New("JumpServer 尚未配置完成")
	}
	asset.Address = strings.TrimSpace(asset.Address)
	asset.Name = strings.TrimSpace(asset.Name)
	if !asset.valid() {
		return store.Host{}, errors.New("请提供完整的 JumpServer 资产地址或名称")
	}
	cfg := DefaultPTYJumpConfig(PTYTemplateJumpServerAsset)
	cfg.JumpServer = &jumpServerTarget{
		Asset: asset, Address: bastion.Address, Port: bastion.Port, Username: bastion.Username,
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return store.Host{}, err
	}
	name := asset.Name
	if name == "" {
		name = asset.Address
	}
	return store.Host{
		Name: name, Address: asset.Address, Port: 22, Username: bastion.Username,
		AuthType: store.AuthInteractive, RouteMode: store.RoutePTYJump,
		JumpIDs: []int64{bastion.ID}, PTYJumpConfig: string(raw),
		ProxyKind: bastion.ProxyKind, ProxyAddress: bastion.ProxyAddress,
		KeepAliveSeconds: bastion.KeepAliveSeconds, GuardEnabled: bastion.GuardEnabled,
		RecordingDisabled: bastion.RecordingDisabled, HighlightScheme: bastion.HighlightScheme,
	}, nil
}

// JumpServerAssetForHost returns the original asset even when its tab uses a local alias.
func JumpServerAssetForHost(host, bastion store.Host) (JumpServerAsset, bool) {
	var cfg PTYJumpConfig
	if host.RouteMode != store.RoutePTYJump || len(host.JumpIDs) != 1 || host.JumpIDs[0] != bastion.ID ||
		json.Unmarshal([]byte(host.PTYJumpConfig), &cfg) != nil ||
		cfg.Template != PTYTemplateJumpServerAsset || !cfg.JumpServer.matches(bastion) {
		return JumpServerAsset{}, false
	}
	return cfg.JumpServer.Asset, true
}

// ListJumpServerAssets uses a dedicated PTY on the same verified connection as
// future asset sessions. Closing the picker must not close a sibling terminal.
func ListJumpServerAssets(ctx context.Context, cfg BridgeConfig) ([]JumpServerAsset, error) {
	if cfg.Vault == nil || !cfg.Vault.IsUnlocked() {
		return nil, crypto.ErrVaultLocked
	}
	if cfg.Host == nil || cfg.Store == nil || !cfg.Host.IsJumpServer || cfg.Host.ID <= 0 {
		return nil, errors.New("请选择已保存的 JumpServer")
	}
	// A list row does not contain the encrypted credential. Read the full
	// record and make sure an edit did not change the selected identity.
	host, err := cfg.Store.GetHost(cfg.Host.ID)
	if err != nil {
		return nil, err
	}
	if !host.IsJumpServer || host.RouteMode == store.RoutePTYJump || host.Address != cfg.Host.Address ||
		host.Port != cfg.Host.Port || host.Username != cfg.Host.Username {
		return nil, errors.New("JumpServer 已变更，请重新选择")
	}
	cfg.Host = host
	hops, err := cfg.Store.ResolveRoute(ctx, *host)
	if err != nil {
		return nil, err
	}
	_, clients, _, release, err := connectSSHHosts(ctx, cfg, hops, true, true)
	if err != nil {
		return nil, err
	}
	defer release()
	// A wide, read-only inventory channel avoids wrapping ordinary columns;
	// it has no use for a forwarded agent, even if the raw terminal enables it.
	host.ForwardAgent = false
	shell, err := openPTYShell(ctx, clients[len(clients)-1], host, jumpMenuColumns, jumpMenuRows, "")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	stop := context.AfterFunc(ctx, shell.close)
	defer func() {
		if stop() {
			shell.close()
		}
	}()
	go io.Copy(io.Discard, shell.stderr)
	chunks := make(chan []byte)
	go func() {
		defer close(chunks)
		for {
			buf := make([]byte, 8192)
			n, err := shell.stdout.Read(buf)
			if n > 0 {
				select {
				case chunks <- buf[:n]:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	menu := jumpServerMenu{ctx: ctx, chunks: chunks, write: shell.stdin.Write, timeout: defaultPTYStepTimeoutSec * time.Second}
	assets, err := menu.listAssets()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("获取 JumpServer 资产失败：%w", err)
	}
	return assets, nil
}

// Keep just the current automatic menu out of terminal scrollback. Each
// recognized prompt is discarded immediately before its reply. The final
// screen (a shell prompt, an error, or a menu awaiting manual input) is
// replayed verbatim, in order, before forwarding subsequent terminal bytes.
type jumpServerScreen struct {
	mu      sync.Mutex
	pending []byte
	tap     chan []byte
	out     *memStream

	resizeMu sync.Mutex
	viewport []byte
}

// While the menu is open, remember the latest resize from the real pane.
func (s *jumpServerScreen) deferResize(cols, rows, cellWidth, cellHeight int) bool {
	s.resizeMu.Lock()
	defer s.resizeMu.Unlock()
	if s.viewport == nil {
		return false
	}
	s.viewport = ptyWindowChangePayload(cols, rows, cellWidth, cellHeight)
	return true
}

func (s *LiveSession) restoreJumpServerViewport() {
	menu := s.jumpMenu
	menu.resizeMu.Lock()
	defer menu.resizeMu.Unlock()
	_, _ = s.session.SendRequest("window-change", false, menu.viewport)
	menu.viewport = nil
}

func (s *jumpServerScreen) capture(data []byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tap == nil {
		return false
	}
	start := len(s.pending)
	s.pending = append(s.pending, data...)
	if len(s.pending) <= maxMenuBytes {
		select {
		case s.tap <- s.pending[start:]:
			return true
		default:
		}
	}
	// Never select a row from a partial table when the reader falls behind.
	close(s.tap)
	s.revealLocked()
	return true
}

func (s *jumpServerScreen) advance() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tap == nil {
		return errors.New("JumpServer 菜单未能完整读取")
	}
	// An account picker can stay open while the server changes its menu.
	for len(s.tap) > 0 {
		if len(bytes.TrimSpace(stripANSIForMatch(<-s.tap))) != 0 {
			return errors.New("JumpServer 菜单已更新，请重新选择")
		}
	}
	s.pending = nil
	return nil
}

func (s *jumpServerScreen) reveal() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revealLocked()
}

func (s *jumpServerScreen) revealLocked() {
	s.tap = nil
	_, _ = s.out.Write(s.pending)
	s.pending = nil
}
