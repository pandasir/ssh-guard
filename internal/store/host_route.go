package store

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// SameSSHRoute compares the endpoint and routing choices referenced by an
// operation, ignoring unrelated edits to tags, display settings and notes.
func (h Host) SameSSHRoute(other Host) bool {
	return h.ID == other.ID && h.Username == other.Username && h.Address == other.Address && h.Port == other.Port &&
		normalizeRouteMode(h.RouteMode) == normalizeRouteMode(other.RouteMode) && h.IsJumpServer == other.IsJumpServer &&
		h.ProxyKind == other.ProxyKind && h.ProxyAddress == other.ProxyAddress && h.ProxyCmdBin == other.ProxyCmdBin &&
		slices.Equal(h.ProxyCmdArgs, other.ProxyCmdArgs) && slices.Equal(h.JumpIDs, other.JumpIDs)
}

// ResolveRoute snapshots the saved jump configurations and returns endpoints
// in connection order, ending with target.
func (s *Store) ResolveRoute(ctx context.Context, target Host) ([]Host, error) {
	if target.RoutePending {
		return nil, fmt.Errorf("%s：请在主机设置中确认连接路由", target.Name)
	}
	if len(target.JumpIDs) == 0 {
		return []Host{target}, nil
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	route, err := resolveJumps(target, func(id int64) (*Host, error) {
		return scanHost(tx.QueryRowContext(ctx, hostFullQuery+" WHERE h.id = ?", id))
	})
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return route, nil
}

func resolveJumps(target Host, lookup func(int64) (*Host, error)) ([]Host, error) {
	var route []Host
	ids := make(map[int64]bool)
	endpoints := make(map[string]bool)
	var add func(Host) error
	add = func(h Host) error {
		if len(ids) >= 32 {
			return fmt.Errorf("%s：跳板链最多支持 32 个端点", h.Name)
		}
		address := strings.ToLower(h.Address)
		if ip, err := netip.ParseAddr(address); err == nil {
			address = ip.Unmap().String()
		}
		endpoint := net.JoinHostPort(address, strconv.Itoa(h.Port))
		if ids[h.ID] || endpoints[endpoint] {
			return fmt.Errorf("%s (%s)：跳板链存在环或重复端点", h.Name, endpoint)
		}
		if h.RoutePending {
			return fmt.Errorf("%s (%s)：跳板路由待配置", h.Name, endpoint)
		}
		ids[h.ID], endpoints[endpoint] = true, true
		for _, id := range h.JumpIDs {
			if ids[id] {
				return fmt.Errorf("%s (%s)：跳板链包含重复主机 #%d", h.Name, endpoint, id)
			}
			jump, err := lookup(id)
			if err != nil {
				return fmt.Errorf("%s：读取跳板 #%d 失败：%w", h.Name, id, err)
			}
			if err := add(*jump); err != nil {
				return err
			}
		}
		route = append(route, h)
		return nil
	}
	if err := add(target); err != nil {
		return nil, err
	}
	return route, nil
}

func (s *Store) JumpReferences(id int64) ([]string, error) {
	rows, err := s.db.Query("SELECT h.name FROM host_jumps j JOIN hosts h ON j.host_id = h.id WHERE j.jump_id = ? ORDER BY h.name", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}
