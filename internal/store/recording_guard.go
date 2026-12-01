package store

import (
	"context"
	"time"

	"ssh-guard/internal/crypto"
)

func (s *Store) PendingRecordings(ctx context.Context, after string) ([]Recording, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,host_id,host_name,client_ip,file_path,started_at,ended_at,size_bytes,format,state,enc_dek FROM recordings WHERE format = 'encrypted' AND state IN ('writing','failed') AND id > ? ORDER BY id LIMIT 32`, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Recording
	for rows.Next() {
		var rec Recording
		if err := rows.Scan(&rec.ID, &rec.HostID, &rec.HostName, &rec.ClientIP, &rec.FilePath, &rec.StartedAt, &rec.EndedAt, &rec.SizeBytes, &rec.Format, &rec.State, &rec.EncDEK); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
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
	state := "failed"
	if complete {
		state = "complete"
	}
	_, err := s.db.Exec(`UPDATE recordings SET ended_at = ?, retention_ended_ns = ?, size_bytes = ?, state = ? WHERE id = ?`, endedAt, endedAt.UnixNano(), size, state, id)
	return err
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
	_, err = tx.ExecContext(ctx, `INSERT INTO recordings (id,host_id,host_name,client_ip,file_path,started_at,ended_at,size_bytes,format,enc_dek,state,retention_ended_ns) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, rec.ID, rec.HostID, rec.HostName, rec.ClientIP, rec.FilePath, rec.StartedAt, rec.StartedAt, 0, "encrypted", wrapped, "writing", rec.StartedAt.UnixNano())
	if err != nil {
		return err
	}
	return vault.CommitAt(revision, false, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return tx.Commit()
	})
}
