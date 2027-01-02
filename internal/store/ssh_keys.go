package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"ssh-guard/internal/crypto"
)

type SSHKey struct {
	ID             int64
	Name           string
	Secret         crypto.Envelope
	Pass           crypto.Envelope
	Certificate    string `json:",omitempty"`
	CertificateSet bool   `json:"-"`
}

var ErrSSHKeyInUse = errors.New("SSH key is referenced by a host")

func (s *Store) ListSSHKeys() ([]HostLabel, error) {
	rows, err := s.db.Query("SELECT id, name FROM ssh_keys ORDER BY name, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []HostLabel
	for rows.Next() {
		var k HostLabel
		if err := rows.Scan(&k.ID, &k.Name); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

func (s *Store) GetSSHKey(id int64) (*SSHKey, error) {
	return s.GetSSHKeyContext(context.Background(), id)
}

func (s *Store) GetSSHKeyContext(ctx context.Context, id int64) (*SSHKey, error) {
	return scanSSHKey(s.db.QueryRowContext(ctx, sshKeyQuery+" WHERE id = ?", id))
}

const sshKeyQuery = `SELECT id, name, enc_secret_dek, enc_secret_data, enc_pass_dek, enc_pass_data, certificate FROM ssh_keys`

func scanSSHKey(row interface{ Scan(...any) error }) (*SSHKey, error) {
	var key SSHKey
	err := row.Scan(&key.ID, &key.Name, &key.Secret.EncDEK, &key.Secret.EncSecret, &key.Pass.EncDEK, &key.Pass.EncSecret, &key.Certificate)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &key, nil
}

func createSSHKey(db interface {
	Exec(string, ...any) (sql.Result, error)
}, key SSHKey) (int64, error) {
	res, err := db.Exec(`
		INSERT INTO ssh_keys (name, enc_secret_dek, enc_secret_data, enc_pass_dek, enc_pass_data, certificate)
		VALUES (?, ?, ?, ?, ?, ?)
	`, key.Name, key.Secret.EncDEK, key.Secret.EncSecret, key.Pass.EncDEK, key.Pass.EncSecret, key.Certificate)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// SaveSSHKey renames an existing key when its secret envelope is left empty.
func (w *CredentialWriter) SaveSSHKey(key SSHKey) error {
	tx, err := w.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	key.Name = strings.TrimSpace(key.Name)
	if key.ID == 0 {
		_, err = createSSHKey(tx, key)
	} else {
		err = updateSSHKey(tx, key)
	}
	if err != nil {
		return err
	}
	return w.commit(context.Background(), tx)
}

func updateSSHKey(tx *sql.Tx, key SSHKey) error {
	query := "UPDATE ssh_keys SET name = ?"
	args := []any{key.Name}
	if key.Secret.EncDEK != "" || key.Secret.EncSecret != "" {
		query += ", enc_secret_dek = ?, enc_secret_data = ?, enc_pass_dek = ?, enc_pass_data = ?"
		args = append(args, key.Secret.EncDEK, key.Secret.EncSecret, key.Pass.EncDEK, key.Pass.EncSecret)
	}
	if key.CertificateSet {
		query += ", certificate = ?"
		args = append(args, key.Certificate)
	}
	res, err := tx.Exec(query+" WHERE id = ?", append(args, key.ID)...)
	if err != nil {
		return err
	}
	count, err := res.RowsAffected()
	if err == nil && count == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) DeleteSSHKey(id int64) error {
	res, err := s.db.Exec(`
		DELETE FROM ssh_keys WHERE id = ? AND NOT EXISTS (SELECT 1 FROM hosts WHERE ssh_key_id = ?)
	`, id, id)
	if err != nil {
		return err
	}
	count, err := res.RowsAffected()
	if err != nil || count != 0 {
		return err
	}
	var exists bool
	if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM hosts WHERE ssh_key_id = ?)", id).Scan(&exists); err != nil {
		return fmt.Errorf("check SSH key references: %w", err)
	}
	if exists {
		return ErrSSHKeyInUse
	}
	return ErrNotFound
}
