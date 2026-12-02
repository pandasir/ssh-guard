package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"ssh-guard/internal/crypto"
)

// QuickUnlock is local metadata and ciphertext. The key that opens Sealed is
// held by the platform and this table is excluded from portable backups.
type QuickUnlock struct {
	ID, Scope, Boot, Biometry string
	Verified                  time.Duration
	Sealed                    []byte
}

func (s *Store) QuickUnlock(scope string) (QuickUnlock, error) {
	var r QuickUnlock
	err := s.db.QueryRow(`SELECT id, local_scope, boot, verified_ns, biometry, sealed
		FROM vault_quick_unlock WHERE local_scope = ? AND state = 'active'`, scope).
		Scan(&r.ID, &r.Scope, &r.Boot, &r.Verified, &r.Biometry, &r.Sealed)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return r, err
}

// UseQuickUnlock orders final vault unlock against revocation or password
// changes in other processes. The callback must not access SQLite.
func (s *Store) UseQuickUnlock(r QuickUnlock, meta crypto.VaultMeta, unlock func() error) error {
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer conn.ExecContext(ctx, "ROLLBACK")
	stored, err := readVaultMeta(conn.QueryRowContext(ctx, vaultMetaQuery))
	if err != nil {
		return err
	}
	if *stored != meta {
		return ErrVaultChanged
	}
	var active bool
	err = conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM vault_quick_unlock
		WHERE id = ? AND local_scope = ? AND boot = ? AND verified_ns = ? AND biometry = ? AND sealed = ? AND state = 'active')`,
		r.ID, r.Scope, r.Boot, r.Verified, r.Biometry, r.Sealed).Scan(&active)
	if err != nil {
		return err
	}
	if !active {
		return ErrVaultChanged
	}
	return unlock()
}

func (s *Store) ReserveQuickUnlock(ctx context.Context, r QuickUnlock) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO vault_quick_unlock
		(id, local_scope, boot, verified_ns, biometry, sealed, state) VALUES (?, ?, ?, ?, ?, ?, 'pending')`,
		r.ID, r.Scope, r.Boot, r.Verified, r.Biometry, r.Sealed)
	return err
}

func (s *Store) ActivateQuickUnlock(ctx context.Context, id, scope string, vault *crypto.Vault, revision uint64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE vault_quick_unlock SET state = 'revoked', sealed = X''
		WHERE local_scope = ? AND state = 'active'`, scope); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE vault_quick_unlock SET state = 'active'
		WHERE id = ? AND local_scope = ? AND state = 'pending'`, id, scope)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return ErrVaultChanged
	}
	return commitVaultWrite(ctx, tx, vault, revision)
}

func (s *Store) RevokeQuickUnlock(scope, id string) error {
	_, err := s.db.Exec(`UPDATE vault_quick_unlock SET state = 'revoked', sealed = X''
		WHERE local_scope = ? AND (? = '' OR id = ?)`, scope, id, id)
	return err
}

func (s *Store) ExpirePendingQuickUnlock(scope, boot string, cutoff time.Duration) error {
	_, err := s.db.Exec(`UPDATE vault_quick_unlock SET state = 'revoked', sealed = X''
		WHERE local_scope = ? AND state = 'pending' AND (boot <> ? OR verified_ns <= ?)`, scope, boot, cutoff)
	return err
}

func (s *Store) RevokedQuickUnlock(scope string) ([]string, error) {
	rows, err := s.db.Query(`SELECT id FROM vault_quick_unlock WHERE local_scope = ? AND state = 'revoked'`, scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) ForgetRevokedQuickUnlock(scope, id string) error {
	_, err := s.db.Exec(`DELETE FROM vault_quick_unlock WHERE local_scope = ? AND id = ? AND state = 'revoked'`, scope, id)
	return err
}

func revokeAllQuickUnlock(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `UPDATE vault_quick_unlock SET state = 'revoked', sealed = X''`)
	return err
}
