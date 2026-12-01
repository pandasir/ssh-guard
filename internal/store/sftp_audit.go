package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"ssh-guard/internal/privatefile"
)

var auditOwnerPattern = regexp.MustCompile(`^[A-Z2-7]{16,128}$`)

type SFTPAuditIntent struct {
	OperationID, SessionID, BatchID, ItemID                          string
	HostID                                                           int64
	HostName, ClientIP, Event, RemotePath, TargetPath, RequestedMode string
}

func (s *Store) startSFTPAuditOwner(dir string) error {
	dir = filepath.Join(dir, ".sftp-audit-locks")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	owner := rand.Text()
	lock, err := privatefile.TryLock(filepath.Join(dir, owner+".lock"))
	if err != nil {
		return err
	}
	s.auditOwner, s.auditDir, s.auditLock = owner, dir, lock
	s.auditCond = sync.NewCond(&s.auditMu)
	s.auditActive = make(map[string]bool)
	if err := s.recoverSFTPAudits(context.Background()); err != nil {
		lock.Close()
		s.auditLock = nil
		return err
	}
	return nil
}

func (s *Store) recoverSFTPAudits(ctx context.Context) error {
	var after string
	for {
		rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT operation_owner FROM audit_logs WHERE result='pending' AND operation_owner<>'' AND operation_owner>? ORDER BY operation_owner LIMIT 32`, after)
		if err != nil {
			return err
		}
		var owners []string
		for rows.Next() {
			var owner string
			if err := rows.Scan(&owner); err != nil {
				rows.Close()
				return err
			}
			owners = append(owners, owner)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, owner := range owners {
			after = owner
			if owner == s.auditOwner || !auditOwnerPattern.MatchString(owner) {
				continue
			}
			lock, err := privatefile.TryLock(filepath.Join(s.auditDir, owner+".lock"))
			if errors.Is(err, privatefile.ErrLockBusy) {
				continue
			}
			if err != nil {
				return err
			}
			_, err = s.db.ExecContext(ctx, `UPDATE audit_logs SET result='unknown',reason='interrupted' WHERE operation_owner=? AND result='pending'`, owner)
			lock.Close()
			if err != nil {
				return err
			}
		}
		if len(owners) < 32 {
			return nil
		}
	}
}

func (s *Store) BeginSFTPAudits(ctx context.Context, intents []SFTPAuditIntent) error {
	if len(intents) == 0 {
		return nil
	}
	s.auditMu.Lock()
	defer s.auditMu.Unlock()
	if s.auditClosing {
		return errors.New("审计数据库正在关闭")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, item := range intents {
		_, err = tx.ExecContext(ctx, `INSERT INTO audit_logs(host_id,host_name,event_type,severity,client_ip,operation_id,session_id,batch_id,item_id,remote_path,target_path,requested_mode,result,operation_owner) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, item.HostID, item.HostName, item.Event, "INFO", item.ClientIP, item.OperationID, item.SessionID, item.BatchID, item.ItemID, item.RemotePath, item.TargetPath, item.RequestedMode, "pending", s.auditOwner)
		if err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, item := range intents {
		s.auditActive[item.OperationID] = false
	}
	return nil
}

func (s *Store) FinishSFTPAudit(operationID, result, reason string, bytes int64, until ...<-chan struct{}) error {
	s.auditMu.Lock()
	settling, ok := s.auditActive[operationID]
	if !ok || settling {
		s.auditMu.Unlock()
		return sql.ErrNoRows
	}
	s.auditActive[operationID] = true
	s.auditMu.Unlock()
	release := func() {
		s.auditMu.Lock()
		delete(s.auditActive, operationID)
		s.auditCond.Broadcast()
		s.auditMu.Unlock()
	}
	defer func() {
		if len(until) == 0 || until[0] == nil {
			release()
			return
		}
		select {
		case <-until[0]:
			release()
		default:
			go func() { <-until[0]; release() }()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	updated, err := s.db.ExecContext(ctx, `UPDATE audit_logs SET result=?,reason=?,bytes_transferred=? WHERE operation_id=? AND operation_owner=? AND result='pending'`, result, reason, bytes, operationID, s.auditOwner)
	if err != nil {
		return err
	}
	count, err := updated.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return sql.ErrNoRows
	}
	return nil
}
