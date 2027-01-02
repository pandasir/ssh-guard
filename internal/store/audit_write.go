package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// sqlite3_interrupt cannot wake the driver's busy-timeout sleep. For an
// interruptible, single-statement audit write, wait for other writers in Go
// instead. Release our only connection between tries so reads can continue.
func (s *Store) execAudit(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if ctx.Done() == nil {
		return s.db.ExecContext(ctx, query, args...)
	}
	ctx, cancel := context.WithTimeout(ctx, storeBusyTimeout)
	defer cancel()
	for {
		result, err := s.tryAudit(ctx, query, args...)
		var busy *sqlite.Error
		if !errors.As(err, &busy) || busy.Code()&0xff != sqlite3.SQLITE_BUSY {
			return result, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func (s *Store) tryAudit(ctx context.Context, query string, args ...any) (sql.Result, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	// The pragmas are connection-local. Complete both even on cancellation.
	if _, err := conn.ExecContext(context.Background(), "PRAGMA busy_timeout=0"); err != nil {
		return nil, err
	}
	result, err := conn.ExecContext(ctx, query, args...)
	if _, restoreErr := conn.ExecContext(context.Background(), restoreBusyTimeout); restoreErr != nil {
		// Never give the rest of the application a connection with waits disabled.
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	}
	return result, err
}
