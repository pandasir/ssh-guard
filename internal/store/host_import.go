package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

type ImportJump struct {
	Alias    string
	HostID   int64
	Address  string
	Port     int
	Username string
}

type ImportHost struct {
	Host      Host
	Key       *SSHKey
	Jumps     []ImportJump
	GroupPath string
}

// ImportHosts writes only confirmed hosts, key material supplied as envelopes,
// and their routes. A conflict with the current inventory aborts the batch.
func (w *CredentialWriter) ImportHosts(ctx context.Context, batch []ImportHost) error {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	inventory, err := importedInventory(ctx, tx)
	if err != nil {
		return err
	}
	byName := make(map[string]int, len(batch))
	for i, item := range batch {
		h := item.Host
		name := strings.ToLower(h.Name)
		if _, duplicate := byName[name]; duplicate {
			return fmt.Errorf("重复的导入别名 %q", h.Name)
		}
		byName[name] = i
		for _, current := range inventory {
			if strings.EqualFold(current.Name, h.Name) || sameImportedEndpoint(current, h.Address, h.Port, h.Username) {
				return fmt.Errorf("导入主机 %q 与现有主机 %q 冲突，请重新预览", h.Name, current.Name)
			}
		}
	}
	pending := make([]bool, len(batch))
	checked := make([]bool, len(batch))
	for i := range batch {
		if err := checkImportedRoute(batch, byName, inventory, checked, pending, i); err != nil {
			return err
		}
	}
	ids := make([]int64, len(batch))
	groups := make(map[string]int64)
	for i, item := range batch {
		h := item.Host
		h.RoutePending = pending[i]
		if item.GroupPath != "" {
			path, err := NormalizeGroupPath(item.GroupPath)
			if err != nil {
				return err
			}
			if groups[path] == 0 {
				group, err := ensureGroup(tx, path)
				if err != nil {
					return err
				}
				groups[path] = group.ID
			}
			h.GroupID = groups[path]
		}
		if item.Key != nil {
			key := *item.Key
			key.Name, err = availableImportedKeyName(tx, item.Key.Name)
			if err != nil {
				return err
			}
			h.SSHKeyID, err = createSSHKey(tx, key)
			if err != nil {
				return err
			}
			h.AuthType = AuthPrivateKey
		}
		ids[i], err = createHost(tx, &h)
		if err != nil {
			return err
		}
	}
	for i, item := range batch {
		if pending[i] {
			continue
		}
		jumps := make([]int64, 0, len(item.Jumps))
		for _, jump := range item.Jumps {
			id := jump.HostID
			if id == 0 {
				id = ids[byName[strings.ToLower(jump.Alias)]]
			}
			jumps = append(jumps, id)
		}
		if err := saveHostJumps(tx, ids[i], jumps); err != nil {
			return err
		}
	}
	return w.commit(ctx, tx)
}

func importedInventory(ctx context.Context, tx *sql.Tx) (map[int64]Host, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id, name, address, port, username, route_pending FROM hosts")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hosts := make(map[int64]Host)
	for rows.Next() {
		var h Host
		if err := rows.Scan(&h.ID, &h.Name, &h.Address, &h.Port, &h.Username, &h.RoutePending); err != nil {
			return nil, err
		}
		hosts[h.ID] = h
	}
	return hosts, rows.Err()
}

func sameImportedEndpoint(host Host, address string, port int, username string) bool {
	if host.Port != port || host.Username != username {
		return false
	}
	if strings.EqualFold(host.Address, address) {
		return true
	}
	a, errA := netip.ParseAddr(host.Address)
	b, errB := netip.ParseAddr(address)
	return errA == nil && errB == nil && a.Unmap() == b.Unmap()
}

func checkImportedRoute(batch []ImportHost, byName map[string]int, inventory map[int64]Host, checked, pending []bool, i int) error {
	if checked[i] {
		return nil
	}
	checked[i], pending[i] = true, true
	blocked := batch[i].Host.RoutePending
	for _, jump := range batch[i].Jumps {
		if jump.HostID != 0 {
			h, exists := inventory[jump.HostID]
			if !exists || !sameImportedEndpoint(h, jump.Address, jump.Port, jump.Username) {
				return fmt.Errorf("主机 %q 的跳板已更改，请重新预览", batch[i].Host.Name)
			}
			blocked = blocked || h.RoutePending
			continue
		}
		j, exists := byName[strings.ToLower(jump.Alias)]
		if !exists {
			blocked = true
			continue
		}
		if err := checkImportedRoute(batch, byName, inventory, checked, pending, j); err != nil {
			return err
		}
		blocked = blocked || pending[j]
	}
	pending[i] = blocked
	return nil
}

func saveHostJumps(tx sqlExecutor, hostID int64, jumps []int64) error {
	for pos, jumpID := range jumps {
		if _, err := tx.Exec("INSERT INTO host_jumps (host_id, position, jump_id) VALUES (?, ?, ?)", hostID, pos, jumpID); err != nil {
			return err
		}
	}
	return nil
}

func availableImportedKeyName(tx *sql.Tx, base string) (string, error) {
	name := base
	for suffix := 2; ; suffix++ {
		var id int64
		err := tx.QueryRow("SELECT id FROM ssh_keys WHERE name = ?", name).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return name, nil
		}
		if err != nil {
			return "", err
		}
		name = fmt.Sprintf("%s %d", base, suffix)
	}
}
