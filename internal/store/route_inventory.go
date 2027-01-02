package store

import (
	"context"
	"database/sql"
	"encoding/json"
)

const inventoryRevisionQuery = "SELECT revision FROM inventory_revision WHERE id = 1"

func (s *Store) InventoryRevision(ctx context.Context) (int64, error) {
	var revision int64
	err := s.db.QueryRowContext(ctx, inventoryRevisionQuery).Scan(&revision)
	return revision, err
}

// RouteInventory contains only the requested endpoints and their dependencies.
// All rows, including the revision, belong to a single SQLite read snapshot.
type RouteInventory struct {
	Revision int64
	hosts    map[int64]*Host
	Groups   map[int64]string
	Keys     map[int64]SSHKey
}

func (inv *RouteInventory) ResolveRoute(id int64) ([]Host, error) {
	target := inv.hosts[id]
	if target == nil || target.RoutePending {
		return nil, ErrNotFound
	}
	if len(target.JumpIDs) == 0 {
		return []Host{*target}, nil
	}
	return resolveJumps(*target, func(id int64) (*Host, error) {
		h := inv.hosts[id]
		if h == nil {
			return nil, ErrNotFound
		}
		return h, nil
	})
}

func (s *Store) ReadRouteInventory(ctx context.Context, ids []int64) (*RouteInventory, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	inv := &RouteInventory{hosts: make(map[int64]*Host, len(ids))}
	if err := tx.QueryRowContext(ctx, inventoryRevisionQuery).Scan(&inv.Revision); err != nil {
		return nil, err
	}
	// UNION deduplicates shared jumps and terminates cycles. ResolveRoute
	// validates each ordered chain with the same checks as an ordinary dial.
	const selected = `WITH RECURSIVE selected(id) AS (
		SELECT value FROM json_each(?)
		UNION
		SELECT j.jump_id FROM selected JOIN host_jumps j ON j.host_id = selected.id
	) `
	var keyIDs, groupIDs []int64
	err = readInventoryRows(ctx, tx, selected+hostFullQuery+" WHERE h.id IN (SELECT id FROM selected)", ids, func(rows *sql.Rows) error {
		host, err := scanHost(rows)
		if err != nil {
			return err
		}
		inv.hosts[host.ID] = host
		if host.SSHKeyID != 0 {
			keyIDs = append(keyIDs, host.SSHKeyID)
		}
		if host.GroupID != 0 {
			groupIDs = append(groupIDs, host.GroupID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	const selectedIDs = " WHERE id IN (SELECT value FROM json_each(?))"
	inv.Groups = make(map[int64]string)
	err = readInventoryRows(ctx, tx, "SELECT id, name FROM host_groups"+selectedIDs, groupIDs, func(rows *sql.Rows) error {
		var group HostLabel
		if err := rows.Scan(&group.ID, &group.Name); err != nil {
			return err
		}
		inv.Groups[group.ID] = group.Name
		return nil
	})
	if err != nil {
		return nil, err
	}
	inv.Keys = make(map[int64]SSHKey)
	err = readInventoryRows(ctx, tx, sshKeyQuery+selectedIDs, keyIDs, func(rows *sql.Rows) error {
		key, err := scanSSHKey(rows)
		if err != nil {
			return err
		}
		inv.Keys[key.ID] = *key
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return inv, nil
}

func readInventoryRows(ctx context.Context, tx *sql.Tx, query string, ids []int64, read func(*sql.Rows) error) error {
	if len(ids) == 0 {
		return nil
	}
	encoded, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, query, string(encoded))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := read(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}
