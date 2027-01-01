package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"ssh-guard/internal/crypto"
)

// A workspace contains references, never a copy of a Host or a live session.
// Both its name and its directory hints stay inside the vault envelope.
type Workspace struct {
	ID       int64 `json:"-"`
	Revision int64 `json:"-"`
	Name     string
	Active   int
	Groups   []WorkspacePane
}

type WorkspacePane struct {
	First    *WorkspacePane `json:",omitempty"`
	Second   *WorkspacePane `json:",omitempty"`
	Vertical bool           `json:",omitempty"`
	Percent  float32        `json:",omitempty"`
	Current  bool           `json:",omitempty"`
	Local    bool           `json:",omitempty"`
	HostID   int64          `json:",omitempty"`
	Address  string         `json:",omitempty"`
	Username string         `json:",omitempty"`
	Port     int            `json:",omitempty"`
	Dir      string         `json:",omitempty"`
	Files    string         `json:",omitempty"`
	Tmux     string         `json:",omitempty"`
}

var ErrWorkspaceChanged = errors.New("工作区已变更，请重新打开工作区列表")

func (s *Store) ListWorkspaces(ctx context.Context, vault *crypto.Vault) ([]Workspace, error) {
	return readWorkspaces(ctx, s.db, vault)
}

func readWorkspaces(ctx context.Context, db sqlExecutor, vault *crypto.Vault) ([]Workspace, error) {
	revision, err := vault.Revision()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id,revision,enc_layout_dek,enc_layout_data FROM workspaces ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Workspace
	for rows.Next() {
		var item Workspace
		var env crypto.Envelope
		if err := rows.Scan(&item.ID, &item.Revision, &env.EncDEK, &env.EncSecret); err != nil {
			return nil, err
		}
		plain, err := vault.DecryptSecret(&env)
		if err != nil {
			return nil, err
		}
		err = json.Unmarshal(plain, &item)
		crypto.Zeroize(plain)
		if err != nil {
			return nil, err
		}
		list = append(list, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := vault.CommitAt(revision, false, ctx.Err); err != nil {
		return nil, err
	}
	return list, nil
}

func (s *Store) SaveWorkspace(ctx context.Context, vault *crypto.Vault, item Workspace) error {
	item.Name = strings.TrimSpace(item.Name)
	if !validLabel(item.Name, 256) || item.Active < 0 || item.Active >= len(item.Groups) {
		return errors.New("工作区名称或布局无效")
	}
	revision, err := vault.Revision()
	if err != nil {
		return err
	}
	plain, err := json.Marshal(item)
	if err != nil {
		return err
	}
	env, err := vault.EncryptSecret(plain)
	crypto.Zeroize(plain)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if item.ID == 0 {
		_, err = tx.ExecContext(ctx, `INSERT INTO workspaces (enc_layout_dek,enc_layout_data) VALUES (?,?)`, env.EncDEK, env.EncSecret)
	} else {
		err = changeWorkspace(ctx, tx, `UPDATE workspaces SET revision=revision+1,enc_layout_dek=?,enc_layout_data=? WHERE id=? AND revision=?`,
			env.EncDEK, env.EncSecret, item.ID, item.Revision)
	}
	if err != nil {
		return err
	}
	// Check the encrypted names under the SQLite write lock. Another
	// instance could have saved this name while our dialog was open.
	list, err := readWorkspaces(ctx, tx, vault)
	if err != nil {
		return err
	}
	found := false
	for _, existing := range list {
		if strings.EqualFold(existing.Name, item.Name) {
			if found {
				return ErrWorkspaceChanged
			}
			found = true
		}
	}
	return commitVaultWrite(ctx, tx, vault, revision)
}

func (s *Store) DeleteWorkspace(ctx context.Context, vault *crypto.Vault, item Workspace) error {
	revision, err := vault.Revision()
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := changeWorkspace(ctx, tx, `DELETE FROM workspaces WHERE id=? AND revision=?`, item.ID, item.Revision); err != nil {
		return err
	}
	return commitVaultWrite(ctx, tx, vault, revision)
}

func changeWorkspace(ctx context.Context, tx *sql.Tx, query string, args ...any) error {
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return ErrWorkspaceChanged
	}
	return err
}
