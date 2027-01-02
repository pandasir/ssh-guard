package store

import (
	"context"
	"time"

	"ssh-guard/internal/crypto"
)

const RecordingStateFailed = "failed"
const RecordingStateDamaged = "damaged"

func (s *Store) PendingRecordings(ctx context.Context, after string) ([]Recording, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id,host_id,host_name,client_ip,file_path,started_at,ended_at,size_bytes,format,state,enc_dek,source_tag FROM recordings WHERE format = 'encrypted' AND state IN ('writing','failed') AND id > ? ORDER BY id LIMIT 32`, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Recording
	for rows.Next() {
		var rec Recording
		if err := rows.Scan(&rec.ID, &rec.HostID, &rec.HostName, &rec.ClientIP, &rec.FilePath, &rec.StartedAt, &rec.EndedAt, &rec.SizeBytes, &rec.Format, &rec.State, &rec.EncDEK, &rec.SourceTag); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, ctx.Err()
}

// CompleteRecordingRecovery orders publication and its database update against
// vault lock and rotation. A later recovery can retry an interrupted publication.
func (s *Store) CompleteRecordingRecovery(ctx context.Context, vault *crypto.Vault, revision uint64, rec Recording, size int64, publish func() error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ended := time.Now()
	result, err := tx.ExecContext(ctx, `UPDATE recordings SET state='complete', ended_at=?, retention_ended_ns=?, size_bytes=? WHERE id=? AND state IN ('writing','failed') AND enc_dek=?`, ended, ended.UnixNano(), size, rec.ID, rec.EncDEK)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrVaultChanged
	}
	return vault.CommitAt(revision, false, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := publish(); err != nil {
			return err
		}
		return tx.Commit()
	})
}

func (s *Store) FinishEncryptedRecording(id string, endedAt time.Time, size int64, complete bool) error {
	state := RecordingStateFailed
	if complete {
		state = "complete"
	}
	_, err := s.db.Exec(`UPDATE recordings SET ended_at = ?, retention_ended_ns = ?, size_bytes = ?, state = ? WHERE id = ?`, endedAt, endedAt.UnixNano(), size, state, id)
	return err
}

func (s *Store) MarkRecordingRecoveryFailure(ctx context.Context, vault *crypto.Vault, revision uint64, rec Recording, damaged bool) error {
	state := RecordingStateFailed
	if damaged {
		state = RecordingStateDamaged
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE recordings SET state=? WHERE id=? AND format='encrypted' AND state IN ('writing','failed') AND enc_dek=? AND file_path=?`, state, rec.ID, rec.EncDEK, rec.FilePath)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrVaultChanged
	}
	return commitVaultWrite(ctx, tx, vault, revision)
}

func (s *Store) RemoveDamagedRecording(ctx context.Context, vault *crypto.Vault, revision uint64, rec Recording, remove func() error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `DELETE FROM recordings WHERE id=? AND format='encrypted' AND state=? AND enc_dek=? AND file_path=?`, rec.ID, RecordingStateDamaged, rec.EncDEK, rec.FilePath)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotFound
	}
	if err := checkVaultWrite(ctx, tx, vault, revision); err != nil {
		return err
	}
	return vault.CommitAt(revision, false, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := remove(); err != nil {
			return err
		}
		return tx.Commit()
	})
}

// CreateEncryptedRecording commits the wrapped key against the same vault
// revision under which it was created.
func (s *Store) CreateEncryptedRecording(ctx context.Context, vault *crypto.Vault, rec *Recording, key []byte) error {
	revision, err := vault.Revision()
	if err != nil {
		return err
	}
	wrapped, err := vault.WrapRecordingKey(rec.ID, key)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO recordings (id,host_id,host_name,client_ip,file_path,started_at,ended_at,size_bytes,format,enc_dek,state,retention_ended_ns,source_tag)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`, rec.ID, rec.HostID, rec.HostName, rec.ClientIP, rec.FilePath, rec.StartedAt, rec.StartedAt, 0, "encrypted", wrapped, "writing", rec.StartedAt.UnixNano(), rec.SourceTag)
	if err != nil {
		return err
	}
	return commitVaultWrite(ctx, tx, vault, revision)
}
