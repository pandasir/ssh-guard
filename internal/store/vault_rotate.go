package store

import (
	"context"
	"database/sql"
	"errors"

	"ssh-guard/internal/crypto"
)

var ErrVaultChanged = errors.New("保险库密码已更改，请重新解锁后重试")

// CredentialWriter pins the unlock used to prepare host and shared key
// envelopes. Create it before reading or encrypting any credentials. No
// database transaction or vault lock is held while preparing the input.
type CredentialWriter struct {
	db       *sql.DB
	vault    *crypto.Vault
	revision uint64
}

func (s *Store) NewCredentialWriter(vault *crypto.Vault) (*CredentialWriter, error) {
	revision, err := vault.Revision()
	if err != nil {
		return nil, err
	}
	return &CredentialWriter{db: s.db, vault: vault, revision: revision}, nil
}

func (w *CredentialWriter) commit(ctx context.Context, tx *sql.Tx) error {
	return commitVaultWrite(ctx, tx, w.vault, w.revision)
}

// commitVaultWrite must run after the transaction has acquired the SQLite
// write lock so a different process cannot rotate the key before commit.
func commitVaultWrite(ctx context.Context, tx interface {
	sqlExecutor
	Commit() error
}, vault *crypto.Vault, revision uint64) error {
	if err := checkVaultWrite(ctx, tx, vault, revision); err != nil {
		return err
	}
	return vault.CommitAt(revision, false, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return tx.Commit()
	})
}

func checkVaultWrite(ctx context.Context, tx sqlExecutor, vault *crypto.Vault, revision uint64) error {
	stored, err := readVaultMeta(tx.QueryRowContext(ctx, vaultMetaQuery))
	if errors.Is(err, ErrNotFound) {
		return ErrVaultChanged
	}
	if err != nil {
		return err
	}
	meta, err := vault.MetadataAt(revision)
	if err != nil {
		return err
	}
	if *stored != meta {
		return ErrVaultChanged
	}
	return nil
}

// RotateVault checks the current password, replaces only the DEK wrappers and
// the verifier in one transaction, then wipes the active vault key.
func (s *Store) RotateVault(ctx context.Context, active *crypto.Vault, current, next string) error {
	return s.RotateVaultPrepared(ctx, active, current, next, nil)
}

// RotateVaultPrepared invokes prepare after verifying the current password and
// before acquiring the write transaction. It lets callers drain active work.
func (s *Store) RotateVaultPrepared(ctx context.Context, active *crypto.Vault, current, next string, prepare func(context.Context) error) error {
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
	if prepare != nil {
		if err := prepare(ctx); err != nil {
			return err
		}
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
	tx, err := s.beginImmediateTx(ctx)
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
	if err := rotateRecordingKeys(ctx, tx, old, fresh); err != nil {
		return err
	}
	if err := rotateSecretWrappers(ctx, tx, "guard_rules", "enc_pattern", old, fresh); err != nil {
		return err
	}
	if err := rotateSecretWrappers(ctx, tx, "workspaces", "enc_layout", old, fresh); err != nil {
		return err
	}
	for _, prefix := range []string{"enc_config", "enc_key"} {
		if err := rotateSecretWrappers(ctx, tx, "ai_settings", prefix, old, fresh); err != nil {
			return err
		}
	}
	if err := rotateSecretWrappers(ctx, tx, "ai_source_policies", "enc_policy", old, fresh); err != nil {
		return err
	}
	for _, table := range []string{"snippets", "command_history"} {
		if err := rotateSecretWrappers(ctx, tx, table, "enc_cmd", old, fresh); err != nil {
			return err
		}
	}
	if err := rotateSecretWrappers(ctx, tx, "ai_host_memory", "enc_memory", old, fresh); err != nil {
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

func rotateRecordingKeys(ctx context.Context, tx sqlExecutor, source, destination *crypto.Vault) error {
	var after string
	for {
		rows, err := tx.QueryContext(ctx, "SELECT id, enc_dek FROM recordings WHERE id > ? AND enc_dek <> '' ORDER BY id LIMIT 32", after)
		if err != nil {
			return err
		}
		type recordingKey struct{ id, wrapped string }
		var batch []recordingKey
		for rows.Next() {
			var row recordingKey
			if err := rows.Scan(&row.id, &row.wrapped); err != nil {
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
			dek, err := source.UnwrapRecordingKey(row.id, row.wrapped)
			if err != nil {
				return err
			}
			wrapped, err := destination.WrapRecordingKey(row.id, dek)
			crypto.Zeroize(dek)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE recordings SET enc_dek = ? WHERE id = ?", wrapped, row.id); err != nil {
				return err
			}
			after = row.id
		}
		if len(batch) < 32 {
			return nil
		}
	}
}

func rotateSecretWrappers(ctx context.Context, tx sqlExecutor, table, prefix string, source, destination *crypto.Vault) error {
	query := "SELECT id, " + prefix + "_dek, " + prefix + "_data FROM " + table + " WHERE id > ? ORDER BY id LIMIT 32"
	update := "UPDATE " + table + " SET " + prefix + "_dek = ? WHERE id = ?"
	var after int64
	for {
		rows, err := tx.QueryContext(ctx, query, after)
		if err != nil {
			return err
		}
		var batch []credentialWrappers
		for rows.Next() {
			var row credentialWrappers
			if err := rows.Scan(&row.id, &row.secret.EncDEK, &row.secret.EncSecret); err != nil {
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
			wrapped, err := source.Rewrap(row.secret, destination)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, update, wrapped.EncDEK, row.id); err != nil {
				return err
			}
			after = row.id
		}
		if len(batch) < 32 {
			return nil
		}
	}
}

type credentialWrappers struct {
	id           int64
	secret, pass crypto.Envelope
}

func rotateCredentialTable(ctx context.Context, tx sqlExecutor, table string, source, destination *crypto.Vault) error {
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

func readCredentialBatch(ctx context.Context, tx sqlExecutor, table string, after int64, limit int) ([]credentialWrappers, error) {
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

func rotateHostPTYSecrets(ctx context.Context, tx sqlExecutor, source, destination *crypto.Vault) error {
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
