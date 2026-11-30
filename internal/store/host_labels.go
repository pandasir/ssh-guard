package store

import (
	"database/sql"
	"errors"
	"strings"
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

func (s *Store) ListHostLabels(kind HostLabelKind) ([]HostLabel, error) {
	table, err := kind.table()
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query("SELECT id, name FROM " + table + " ORDER BY name, id")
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
	_, err = s.db.Exec("DELETE FROM "+table+" WHERE id = ?", id)
	return err
}

func saveHostRelations(tx *sql.Tx, hostID int64, host *Host) error {
	for _, tagID := range host.TagIDs {
		if _, err := tx.Exec("INSERT INTO host_tags (host_id, tag_id) VALUES (?, ?)", hostID, tagID); err != nil {
			return err
		}
	}
	return saveHostJumps(tx, hostID, host.JumpIDs)
}
