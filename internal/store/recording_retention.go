package store

import (
	"context"
	"database/sql"
	"errors"

	"ssh-guard/internal/crypto"
)

type RecordingRetention struct {
	Enabled  bool
	Days     int64
	MaxBytes int64
}

func (s *Store) GetRecordingRetention(ctx context.Context) (RecordingRetention, error) {
	return readRecordingRetention(ctx, s.db)
}

func readRecordingRetention(ctx context.Context, db interface {
	QueryRow(string, ...any) *sql.Row
}) (RecordingRetention, error) {
	var policy RecordingRetention
	if err := ctx.Err(); err != nil {
		return policy, err
	}
	// Drain bounded recording reads before honoring cancellation. The SQLite
	// driver can lose track of an open statement when QueryContext is interrupted.
	if err := db.QueryRow(`SELECT enabled,days,max_bytes FROM recording_retention WHERE id=1`).Scan(&policy.Enabled, &policy.Days, &policy.MaxBytes); err != nil {
		return policy, err
	}
	return policy, ctx.Err()
}

func (s *Store) SetRecordingRetention(ctx context.Context, policy RecordingRetention) error {
	if policy.Days < 0 || policy.Days > 365000 || policy.MaxBytes < 0 || (policy.Enabled && policy.Days == 0 && policy.MaxBytes == 0) {
		return errors.New("录像保留策略无效")
	}
	_, err := s.db.ExecContext(ctx, `UPDATE recording_retention SET enabled=?,days=?,max_bytes=? WHERE id=1`, policy.Enabled, policy.Days, policy.MaxBytes)
	return err
}

// RetentionCandidates walks completed recordings in stable oldest-first order.
type RetentionCandidate struct {
	Recording
	SortTime int64
}

func (s *Store) RetentionCandidates(ctx context.Context, afterTime int64, afterID string) ([]RetentionCandidate, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id,host_id,host_name,client_ip,file_path,started_at,ended_at,size_bytes,format,state,enc_dek,source_tag,retention_ended_ns FROM recordings WHERE state IN ('complete','deleting') AND (retention_ended_ns > ? OR (retention_ended_ns = ? AND id > ?)) ORDER BY retention_ended_ns,id LIMIT 32`, afterTime, afterTime, afterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []RetentionCandidate
	for rows.Next() {
		var rec RetentionCandidate
		if err := rows.Scan(&rec.ID, &rec.HostID, &rec.HostName, &rec.ClientIP, &rec.FilePath, &rec.StartedAt, &rec.EndedAt, &rec.SizeBytes, &rec.Format, &rec.State, &rec.EncDEK, &rec.SourceTag, &rec.SortTime); err != nil {
			return nil, err
		}
		result = append(result, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, ctx.Err()
}

func (s *Store) MarkRecordingDeleting(ctx context.Context, vault *crypto.Vault, revision uint64, policy RecordingRetention, id string) (bool, error) {
	tx, err := s.beginImmediateTx(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	current, err := readRecordingRetention(ctx, tx)
	if err != nil {
		return false, err
	}
	if current != policy || !current.Enabled {
		return false, nil
	}
	res, err := tx.ExecContext(ctx, `UPDATE recordings SET state='deleting' WHERE id=? AND state IN ('complete','deleting')`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n != 1 {
		return false, err
	}
	err = vault.CommitAt(revision, false, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return tx.Commit()
	})
	return err == nil, err
}

func (s *Store) RemoveDeletedRecording(ctx context.Context, vault *crypto.Vault, revision uint64, policy RecordingRetention, id string, remove func() error) (bool, error) {
	tx, err := s.beginImmediateTx(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	current, err := readRecordingRetention(ctx, tx)
	if err != nil {
		return false, err
	}
	if current != policy || !current.Enabled {
		_, err := tx.ExecContext(ctx, `UPDATE recordings SET state='complete' WHERE id=? AND state='deleting'`, id)
		if err != nil {
			return false, err
		}
		return false, tx.Commit()
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM recordings WHERE id=? AND state='deleting'`, id)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if count != 1 {
		return false, ErrNotFound
	}
	err = vault.CommitAt(revision, false, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := remove(); err != nil {
			return err
		}
		return tx.Commit()
	})
	return err == nil, err
}
