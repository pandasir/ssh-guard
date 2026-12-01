package store

import (
	"context"
	"database/sql"
	"errors"

	"ssh-guard/internal/crypto"
)

var ErrVaultChanged = errors.New("保险库密码已更改，请重新解锁后重试")

// RotateVault checks the current password, replaces only the DEK wrappers and
// the verifier in one transaction, then wipes the active vault key.
func (s *Store) RotateVault(ctx context.Context, active *crypto.Vault, current, next string) error {
	revision, err := active.Revision()
	if err != nil {
		return err
	}
	if current == next {
		return errors.New("新主密码必须与当前主密码不同")
	}
	meta, err := readVaultMeta(s.db.QueryRowContext(ctx, vaultMetaQuery))
	if err != nil {
		return err
	}
	old := crypto.NewVault()
	defer old.Lock()
	if err := old.Unlock(current, meta); err != nil {
		return err
	}
	if !active.HasSameKey(old) {
		return ErrVaultChanged
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	fresh := crypto.NewVault()
	defer fresh.Lock()
	replacement, err := fresh.Setup(next)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stored, err := readVaultMeta(tx.QueryRowContext(ctx, vaultMetaQuery))
	if err != nil {
		return err
	}
	if *stored != *meta {
		return ErrVaultChanged
	}
	for _, table := range []string{"hosts", "ssh_keys"} {
		if err := rotateCredentialTable(ctx, tx, table, old, fresh); err != nil {
			return err
		}
	}
	if err := rotateHostPTYSecrets(ctx, tx, old, fresh); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE vault_meta SET salt_b64 = ?, verifier_b64 = ? WHERE id = 1",
		replacement.SaltBase64, replacement.VerifierBase64); err != nil {
		return err
	}
	return active.CommitAt(revision, true, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return tx.Commit()
	})
}

type credentialWrappers struct {
	id           int64
	secret, pass crypto.Envelope
}

func rotateCredentialTable(ctx context.Context, tx *sql.Tx, table string, source, destination *crypto.Vault) error {
	const batchSize = 32
	var last int64
	for {
		batch, err := readCredentialBatch(ctx, tx, table, last, batchSize)
		if err != nil {
			return err
		}
		for _, row := range batch {
			if err := rewrapCredentials(source, destination, &row.secret, &row.pass); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, "UPDATE "+table+" SET enc_secret_dek = ?, enc_pass_dek = ? WHERE id = ?",
				row.secret.EncDEK, row.pass.EncDEK, row.id)
			if err != nil {
				return err
			}
			last = row.id
		}
		if len(batch) < batchSize {
			return nil
		}
	}
}

func readCredentialBatch(ctx context.Context, tx *sql.Tx, table string, after int64, limit int) ([]credentialWrappers, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id, enc_secret_dek, enc_secret_data, enc_pass_dek, enc_pass_data FROM "+table+
		" WHERE id > ? AND (enc_secret_dek <> '' OR enc_secret_data <> '' OR enc_pass_dek <> '' OR enc_pass_data <> '') ORDER BY id LIMIT ?", after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	batch := make([]credentialWrappers, 0, limit)
	for rows.Next() {
		var row credentialWrappers
		if err := rows.Scan(&row.id, &row.secret.EncDEK, &row.secret.EncSecret, &row.pass.EncDEK, &row.pass.EncSecret); err != nil {
			return nil, err
		}
		batch = append(batch, row)
	}
	return batch, rows.Err()
}

func rotateHostPTYSecrets(ctx context.Context, tx *sql.Tx, source, destination *crypto.Vault) error {
	const batchSize = 32
	var last int64
	for {
		rows, err := tx.QueryContext(ctx, `SELECT id, enc_pty_secret_dek, enc_pty_secret_data, enc_pty_totp_dek, enc_pty_totp_data
			FROM hosts
			WHERE id > ? AND (enc_pty_secret_dek <> '' OR enc_pty_secret_data <> '' OR enc_pty_totp_dek <> '' OR enc_pty_totp_data <> '')
			ORDER BY id LIMIT ?`, last, batchSize)
		if err != nil {
			return err
		}
		batch := make([]credentialWrappers, 0, batchSize)
		for rows.Next() {
			var row credentialWrappers
			if err := rows.Scan(&row.id, &row.secret.EncDEK, &row.secret.EncSecret, &row.pass.EncDEK, &row.pass.EncSecret); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, row)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, row := range batch {
			if err := rewrapCredentials(source, destination, &row.secret, &row.pass); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE hosts SET enc_pty_secret_dek = ?, enc_pty_totp_dek = ? WHERE id = ?",
				row.secret.EncDEK, row.pass.EncDEK, row.id); err != nil {
				return err
			}
			last = row.id
		}
		if len(batch) < batchSize {
			return nil
		}
	}
}
