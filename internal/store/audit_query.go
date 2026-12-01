package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

const auditPageSize = 100

type AuditFilter struct {
	HostID      int64
	Event       string
	Keyword     string
	From, Until time.Time
}

type AuditCursor struct {
	Created string
	ID      int64
}

type AuditPage struct {
	Entries []AuditLog
	Next    *AuditCursor
}

type auditQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func auditPage(ctx context.Context, db auditQueryer, filter AuditFilter, cursor *AuditCursor) (AuditPage, error) {
	query := `SELECT id,host_id,host_name,event_type,severity,client_ip,detail,created_at,COALESCE(operation_id,''),session_id,batch_id,item_id,remote_path,target_path,requested_mode,bytes_transferred,result,reason,CAST(created_at AS TEXT) FROM audit_logs WHERE 1=1`
	var args []any
	if filter.HostID > 0 {
		query += ` AND host_id=?`
		args = append(args, filter.HostID)
	}
	if filter.Event != "" {
		query += ` AND event_type=?`
		args = append(args, filter.Event)
	}
	if !filter.From.IsZero() {
		query += ` AND created_at>=?`
		args = append(args, filter.From.UTC().Format("2006-01-02 15:04:05"))
	}
	if !filter.Until.IsZero() {
		query += ` AND created_at<?`
		args = append(args, filter.Until.UTC().Format("2006-01-02 15:04:05"))
	}
	if filter.Keyword != "" {
		term := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(filter.Keyword)
		term = "%" + term + "%"
		query += ` AND (host_name LIKE ? ESCAPE '\' OR event_type LIKE ? ESCAPE '\' OR detail LIKE ? ESCAPE '\' OR remote_path LIKE ? ESCAPE '\' OR target_path LIKE ? ESCAPE '\')`
		args = append(args, term, term, term, term, term)
	}
	if cursor != nil {
		query += ` AND (created_at<? OR (created_at=? AND id<?))`
		args = append(args, cursor.Created, cursor.Created, cursor.ID)
	}
	query += ` ORDER BY created_at DESC,id DESC LIMIT ?`
	args = append(args, auditPageSize+1)
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return AuditPage{}, err
	}
	defer rows.Close()
	page := AuditPage{Entries: make([]AuditLog, 0, auditPageSize)}
	var last AuditCursor
	for rows.Next() {
		var entry AuditLog
		var raw string
		if err := rows.Scan(&entry.ID, &entry.HostID, &entry.HostName, &entry.EventType, &entry.Severity, &entry.ClientIP, &entry.Detail, &entry.CreatedAt, &entry.OperationID, &entry.SessionID, &entry.BatchID, &entry.ItemID, &entry.RemotePath, &entry.TargetPath, &entry.RequestedMode, &entry.BytesTransferred, &entry.Result, &entry.Reason, &raw); err != nil {
			return AuditPage{}, err
		}
		if len(page.Entries) == auditPageSize {
			page.Next = &last
			break
		}
		page.Entries = append(page.Entries, entry)
		last = AuditCursor{Created: raw, ID: entry.ID}
	}
	return page, rows.Err()
}

func (s *Store) ListAuditPage(ctx context.Context, filter AuditFilter, cursor *AuditCursor) (AuditPage, error) {
	return auditPage(ctx, s.db, filter, cursor)
}
