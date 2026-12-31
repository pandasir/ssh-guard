package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// JumpServerBookmark identifies an asset by its original group, name and
// address on one bastion. Menu numbers only apply to the current page.
type JumpServerBookmark struct {
	BastionID int64  `json:"bastion_id"`
	Name      string `json:"name"`
	Address   string `json:"address"`
	Group     string `json:"group,omitempty"`
	Alias     string `json:"alias"`
	Favorite  bool   `json:"favorite"`
	Manual    bool   `json:"manual"`
}

func (b JumpServerBookmark) trimmed() JumpServerBookmark {
	b.Name = strings.TrimSpace(b.Name)
	b.Address = strings.TrimSpace(b.Address)
	b.Group = strings.TrimSpace(b.Group)
	b.Alias = strings.TrimSpace(b.Alias)
	return b
}

func (b JumpServerBookmark) valid() bool {
	return b.BastionID > 0 && validLabel(b.Address, 512) && !strings.HasPrefix(b.Address, "/") &&
		(b.Name == "" || validLabel(b.Name, 512)) &&
		(b.Group == "" || validLabel(b.Group, 512)) &&
		(b.Alias == "" || validLabel(b.Alias, 512))
}

const listJumpServerBookmarks = `SELECT bastion_id, name, address, asset_group, alias, favorite, manual
	FROM jumpserver_bookmarks ORDER BY bastion_id, name, address, asset_group`

func scanJumpServerBookmark(row *sql.Rows) (JumpServerBookmark, error) {
	var b JumpServerBookmark
	err := row.Scan(&b.BastionID, &b.Name, &b.Address, &b.Group, &b.Alias, &b.Favorite, &b.Manual)
	return b, err
}

func (s *Store) ListJumpServerBookmarks() ([]JumpServerBookmark, error) {
	rows, err := s.db.Query(listJumpServerBookmarks)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var bookmarks []JumpServerBookmark
	for rows.Next() {
		b, err := scanJumpServerBookmark(rows)
		if err != nil {
			return nil, err
		}
		bookmarks = append(bookmarks, b)
	}
	return bookmarks, rows.Err()
}

// SaveJumpServerBookmark removes the local reference when its last preference
// is cleared. The remote inventory itself is never copied into this table.
func (s *Store) SaveJumpServerBookmark(b JumpServerBookmark, h Host) error {
	b = b.trimmed()
	if !b.valid() {
		return errors.New("JumpServer 资产信息无效")
	}
	if !h.IsJumpServer || h.ID != b.BastionID {
		return ErrNotFound
	}
	// Another window can edit the server after this menu was opened. Check
	// the original login under the same write lock as the upsert or delete.
	ctx := context.Background()
	tx, err := s.beginImmediateTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var matches bool
	err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM hosts WHERE id = ? AND is_jumpserver = 1
		AND address = ? AND port = ? AND username = ?)`, h.ID, h.Address, h.Port, h.Username).Scan(&matches)
	if err != nil {
		return err
	}
	if !matches {
		return ErrNotFound
	}
	if !b.Favorite && !b.Manual && b.Alias == "" {
		_, err = tx.Exec(`DELETE FROM jumpserver_bookmarks
			WHERE bastion_id = ? AND name = ? AND address = ? AND asset_group = ?`,
			b.BastionID, b.Name, b.Address, b.Group)
	} else {
		err = insertJumpServerBookmark(ctx, tx, b, true)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Restore rejects duplicate entries, while interactive edits update preferences.
func insertJumpServerBookmark(ctx context.Context, db sqlExecutor, b JumpServerBookmark, update bool) error {
	query := `INSERT INTO jumpserver_bookmarks (bastion_id, name, address, asset_group, alias, favorite, manual)
		VALUES (?, ?, ?, ?, ?, ?, ?)`
	if update {
		query += ` ON CONFLICT (bastion_id, name, address, asset_group) DO UPDATE SET
			alias = excluded.alias, favorite = excluded.favorite, manual = excluded.manual`
	}
	_, err := db.ExecContext(ctx, query, b.BastionID, b.Name, b.Address, b.Group, b.Alias, b.Favorite, b.Manual)
	return err
}
