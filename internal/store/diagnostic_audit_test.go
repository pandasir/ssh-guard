package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
)

func TestDiagnosticAuditIsSingleUseAndMetadataOnly(t *testing.T) {
	s := backupTestStore(t)
	host := Host{ID: 7, Name: "worker", Username: "private-user", Address: "private-endpoint", EncSecretData: "private-secret"}
	d := DiagnosticAudit{TaskID: "task-1", OperationID: "attempt-1", Check: "disk", Step: 2, Attempt: 3, Version: 4}
	if err := s.BeginDiagnostic(t.Context(), host, d, "session-1", true); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginDiagnostic(t.Context(), host, d, "session-1", true); err == nil {
		t.Fatal("duplicate intent accepted")
	}
	if err := s.RecordDiagnosticOverride(t.Context(), host, d, "session-1", []string{"custom:5"}); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishDiagnostic(t.Context(), d.OperationID, "success", true); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishDiagnostic(t.Context(), d.OperationID, "failed", false); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("duplicate callback: %v", err)
	}
	if err := s.RecordDiagnosticSkip(t.Context(), host, "task-1", "skip-1", "kernel", 1, 1, 4, "unauthorized"); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListAuditLogs(10)
	if err != nil || len(rows) != 3 {
		t.Fatalf("rows=%d err=%v", len(rows), err)
	}
	for _, row := range rows {
		if row.HostID != host.ID || row.BatchID != d.TaskID || strings.Contains(row.Detail, "private-") || strings.Contains(row.Detail, "command") {
			t.Fatalf("wrong scope or non-metadata in %s", row.EventType)
		}
	}
	if rows[0].Result != "unauthorized" || rows[0].Reason != "not_executed" || rows[1].EventType != "OVERRIDE_CMD" ||
		rows[1].OperationID == d.OperationID || rows[1].ItemID != "2" || !strings.Contains(rows[1].Detail, d.OperationID) ||
		rows[2].Result != "success" || rows[2].ItemID != "2" || rows[2].OperationID != d.OperationID || rows[2].SessionID != "session-1" {
		t.Fatal("wrong diagnostic correlation")
	}
	for _, text := range []string{`"check":"disk"`, `"version":4`, `"attempt":3`, `"truncated":true`, `"finished_at"`} {
		if !strings.Contains(rows[2].Detail, text) {
			t.Errorf("missing %s in %s", text, rows[2].Detail)
		}
	}
}

func TestDiagnosticAuditRejectsInvalidAndFailedWrites(t *testing.T) {
	s := backupTestStore(t)
	host := Host{ID: 7, Name: "worker"}
	d := DiagnosticAudit{TaskID: "task", OperationID: "attempt", Check: "inode", Step: 1, Attempt: 1, Version: 1}
	for _, check := range []string{"", "disk --flag", "echo arbitrary"} {
		if err := s.RecordDiagnosticSkip(t.Context(), host, "task", "reject", check, 1, 1, 1, "blocked"); err == nil {
			t.Fatal("non-catalog check persisted")
		}
	}
	if err := s.RecordDiagnosticSkip(t.Context(), host, "task", "reject", "disk", 1, 1, 1, "private detail"); err == nil {
		t.Fatal("free-form status persisted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.BeginDiagnostic(ctx, host, d, "session", false); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled start: %v", err)
	}
	if err := s.BeginDiagnostic(t.Context(), host, d, "session", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("PRAGMA query_only=ON"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordDiagnosticOverride(t.Context(), host, d, "session", []string{"custom:7"}); err == nil {
		t.Fatal("override write failure hidden")
	}
	if err := s.FinishDiagnostic(t.Context(), d.OperationID, "failed", false); err == nil {
		t.Fatal("completion write failure hidden")
	}
	rows, err := s.ListAuditLogs(10)
	if err != nil || len(rows) != 1 || rows[0].Result != "pending" {
		t.Fatal("failed write silently completed a pending operation")
	}
}
