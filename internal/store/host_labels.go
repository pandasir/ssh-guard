package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode"
)

type HostLabelKind int

const (
	GroupLabel HostLabelKind = iota
	TagLabel
)

func (k HostLabelKind) table() (string, error) {
	switch k {
	case GroupLabel:
		return "host_groups", nil
	case TagLabel:
		return "tags", nil
	default:
		return "", errors.New("unknown host label kind")
	}
}

type HostLabel struct {
	ID   int64
	Name string
}

var ErrGroupHasChildren = errors.New("group contains subgroups")

// GroupContains matches complete path components, including the group itself.
func GroupContains(parent, path string) bool {
	return parent != "" && (strings.EqualFold(parent, path) ||
		len(path) > len(parent) && path[len(parent)] == '/' && strings.EqualFold(parent, path[:len(parent)]))
}

// NormalizeGroupPath canonicalizes a label for both preview and storage.
// Paths remain ordinary label names so older vault backups preserve group IDs.
func NormalizeGroupPath(name string) (string, error) {
	parts := strings.Split(name, "/")
	for i, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" || part == "." || part == ".." || strings.ContainsFunc(part, unicode.IsControl) {
			return "", errors.New("invalid group path")
		}
		parts[i] = part
	}
	return strings.Join(parts, "/"), nil
}

// ensureGroup reuses the spelling of existing case-insensitive parents.
func ensureGroup(tx *sql.Tx, path string) (HostLabel, error) {
	var group HostLabel
	for _, part := range strings.Split(path, "/") {
		name := part
		if group.ID != 0 {
			name = group.Name + "/" + part
		}
		if _, err := tx.Exec("INSERT INTO host_groups (name) VALUES (?) ON CONFLICT(name) DO NOTHING", name); err != nil {
			return HostLabel{}, err
		}
		if err := tx.QueryRow("SELECT id, name FROM host_groups WHERE name = ?", name).Scan(&group.ID, &group.Name); err != nil {
			return HostLabel{}, err
		}
	}
	return group, nil
}

func (s *Store) saveGroup(id int64, name string) error {
	path, err := NormalizeGroupPath(name)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old string
	if id != 0 {
		if err := tx.QueryRow("SELECT name FROM host_groups WHERE id = ?", id).Scan(&old); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
	}
	if sep := strings.LastIndexByte(path, '/'); sep != -1 {
		if GroupContains(old, path[:sep]) {
			return errors.New("a group cannot be its own parent")
		}
		parent, err := ensureGroup(tx, path[:sep])
		if err != nil {
			return err
		}
		path = parent.Name + path[sep:]
	}
	if id == 0 {
		_, err = tx.Exec("INSERT INTO host_groups (name) VALUES (?)", path)
	} else {
		// Match literal characters (including '_' and '%'), even for Unicode names.
		_, err = tx.Exec(`UPDATE host_groups SET name = ? || substr(name, length(?) + 1)
			WHERE id = ? OR substr(name, 1, length(?) + 1) = (? || '/') COLLATE NOCASE`, path, old, id, old, old)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListHostLabels(kind HostLabelKind) ([]HostLabel, error) {
	return s.ListHostLabelsContext(context.Background(), kind)
}

func (s *Store) ListHostLabelsContext(ctx context.Context, kind HostLabelKind) ([]HostLabel, error) {
	table, err := kind.table()
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id, name FROM " + table + " ORDER BY name, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var labels []HostLabel
	for rows.Next() {
		var l HostLabel
		if err := rows.Scan(&l.ID, &l.Name); err != nil {
			return nil, err
		}
		labels = append(labels, l)
	}
	return labels, rows.Err()
}

// SaveHostLabel creates a label when id is zero and preserves its identity on rename.
func (s *Store) SaveHostLabel(kind HostLabelKind, id int64, name string) error {
	table, err := kind.table()
	if err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("label name cannot be empty")
	}
	if kind == GroupLabel {
		return s.saveGroup(id, name)
	}
	if id == 0 {
		_, err := s.db.Exec("INSERT INTO "+table+" (name) VALUES (?)", name)
		return err
	}
	res, err := s.db.Exec("UPDATE "+table+" SET name = ? WHERE id = ?", name, id)
	if err != nil {
		return err
	}
	count, err := res.RowsAffected()
	if err == nil && count == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) DeleteHostLabel(kind HostLabelKind, id int64) error {
	table, err := kind.table()
	if err != nil {
		return err
	}
	if kind == GroupLabel {
		res, err := s.db.Exec(`DELETE FROM host_groups WHERE id = ? AND NOT EXISTS (
			SELECT 1 FROM host_groups child
			WHERE substr(child.name, 1, length(host_groups.name) + 1) = (host_groups.name || '/') COLLATE NOCASE)`, id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n > 0 {
			return err
		}
		var exists bool
		if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM host_groups WHERE id = ?)", id).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return ErrGroupHasChildren
		}
		return nil
	}
	_, err = s.db.Exec("DELETE FROM "+table+" WHERE id = ?", id)
	return err
}

// A nil GroupID keeps each host's current group. Zero moves hosts to Ungrouped.
type HostLabelChange struct {
	GroupID    *int64
	AddTags    []int64
	RemoveTags []int64
}

// UpdateHostLabels touches only inventory fields. Replaying a change is safe,
// and a stale host or destination rolls back the whole selection.
func (w *CredentialWriter) UpdateHostLabels(ctx context.Context, hostIDs []int64, change HostLabelChange) error {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range hostIDs {
		res, err := tx.ExecContext(ctx, `UPDATE hosts SET group_id = NULLIF(COALESCE(?, group_id), 0),
			updated_at = CURRENT_TIMESTAMP WHERE id = ?`, change.GroupID, id)
		if err != nil {
			return err
		}
		count, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			return ErrNotFound
		}
		for _, tagID := range change.AddTags {
			if _, err := tx.ExecContext(ctx, `INSERT INTO host_tags (host_id, tag_id) VALUES (?, ?)
				ON CONFLICT(host_id, tag_id) DO NOTHING`, id, tagID); err != nil {
				return err
			}
		}
		for _, tagID := range change.RemoveTags {
			if _, err := tx.ExecContext(ctx, "DELETE FROM host_tags WHERE host_id = ? AND tag_id = ?", id, tagID); err != nil {
				return err
			}
		}
	}
	return w.commit(ctx, tx)
}

func saveHostRelations(tx sqlExecutor, hostID int64, host *Host) error {
	for _, tagID := range host.TagIDs {
		if _, err := tx.Exec("INSERT INTO host_tags (host_id, tag_id) VALUES (?, ?)", hostID, tagID); err != nil {
			return err
		}
	}
	return saveHostJumps(tx, hostID, host.JumpIDs)
}
