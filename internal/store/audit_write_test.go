package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestDiagnosticAuditBlockedByOtherWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vault.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	other, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	err = st.AddAuditLogContext(ctx, 1, "fixture", "CONNECT", "INFO", "", "")
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > time.Second {
		t.Fatal("blocked audit exceeded deadline", time.Since(start), err)
	}
	var timeout int64
	if err := st.db.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != storeBusyTimeout.Milliseconds() {
		t.Fatal("ordinary connection lost busy timeout", timeout, err)
	}
	// A concurrent writer which finishes before the deadline should not
	// lose a guard confirmation, duplicate it, or revive the cancelled write.
	rolledBack := make(chan error, 1)
	time.AfterFunc(100*time.Millisecond, func() {
		_, err := other.Exec("ROLLBACK")
		rolledBack <- err
	})
	err = st.RecordGuardOverride(t.Context(), 1, "fixture", "session", "operation", "", "", []string{"rule"})
	if rollbackErr := <-rolledBack; err != nil || rollbackErr != nil {
		t.Fatal("audit failed after contention", err, rollbackErr)
	}
	logs, err := st.ListAuditLogs(10)
	if err != nil || len(logs) != 1 || logs[0].OperationID != "operation" {
		t.Fatal("unexpected audit events", logs, err)
	}
}
