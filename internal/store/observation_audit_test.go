package store

import (
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestObservationAuditClaimsEachVersionHostCheckAndSampleOnce(t *testing.T) {
	ctx := t.Context()
	s := backupTestStore(t)
	host := Host{ID: 7, Name: "test", Username: "private-user", Address: "private-address"}
	point := ObservationAudit{TaskID: "task", OperationID: "sample", Version: 2, Check: "service", Sample: 181}
	if err := s.BeginObservation(ctx, host, point, "", true); err != nil {
		t.Fatal(err)
	}
	if err := s.BindObservationSession(ctx, point, "transport"); err != nil {
		t.Fatal(err)
	}
	if err := s.BindObservationSession(ctx, point, "other"); err == nil {
		t.Fatal("session rebound")
	}
	if err := s.RecordObservationOverride(ctx, host, point, "transport", []string{"custom:5"}); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishDiagnostic(ctx, point.OperationID, "success", false); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishDiagnostic(ctx, point.OperationID, "failed", false); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("late callback changed a sample", err)
	}
	if err := s.RecordObservationSkip(ctx, host, "task", "another", "service", 181, 2, "expired"); err == nil {
		t.Fatal("late skip replaced the same sample")
	}
	for _, next := range []ObservationAudit{
		{TaskID: "task", OperationID: "paused", Check: "service", Sample: 182, Version: 2},
		{TaskID: "task", OperationID: "other-version", Check: "service", Sample: 181, Version: 3},
		{TaskID: "task", OperationID: "other-check", Check: "resources", Sample: 181, Version: 2},
	} {
		if err := s.RecordObservationSkip(ctx, host, next.TaskID, next.OperationID, next.Check, next.Sample, next.Version, "paused"); err != nil {
			t.Fatal(err)
		}
		next.OperationID += "-replay"
		if err := s.BeginObservation(ctx, host, next, "transport", false); err == nil {
			t.Fatal("skipped point replayed")
		}
	}
	if err := s.RecordObservationSkip(ctx, Host{ID: 8}, point.TaskID, "another-host", point.Check, point.Sample, point.Version, "budget"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordObservationSkip(ctx, host, "task", "invalid", "private-unknown-check", 1, 1, "missed"); err == nil {
		t.Fatal("unknown check accepted")
	}
	if err := s.RecordObservationSkip(ctx, host, "task", "invalid", "config", 1, 1, "private-data"); err == nil {
		t.Fatal("nonenum reason accepted")
	}
	if err := s.RecordObservationSkip(ctx, host, "task", "invalid", "config", 513, 1, "missed"); err == nil {
		t.Fatal("out-of-range point accepted")
	}
	if err := s.RecordDiagnosticSkip(ctx, host, "task", "legacy", "service", 181, 1, 1, "blocked"); err == nil {
		t.Fatal("extended legacy diagnostic steps")
	}
	logs, err := s.ListAuditLogs(20)
	if err != nil || len(logs) != 6 {
		t.Fatalf("logs=%v, %v", logs, err)
	}
	for _, log := range logs {
		if strings.Contains(log.Detail, "private-") || log.BatchID != "task" || log.RemotePath != "" || log.TargetPath != "" {
			t.Fatalf("unsafe event: %+v", log)
		}
		if log.EventType == "AI_DIAGNOSTIC" && (!strings.Contains(log.Detail, `"mode":"observation"`) || !strings.Contains(log.Detail, `"sample":`)) {
			t.Fatalf("missing observation identity: %+v", log)
		}
		if log.OperationID == point.OperationID && (log.SessionID != "transport" || log.ItemID != "181" || log.Reason != "confirmed" || log.Result != "success") {
			t.Fatalf("lost decision: %+v", log)
		}
	}
}

func TestObservationReleaseTimeUsesCompletedAudit(t *testing.T) {
	s, host := remediationStore(t)
	r := remediationRecord()
	r.Kind = "reload"
	if err := s.BeginRemediation(t.Context(), host, r); err != nil {
		t.Fatal(err)
	}
	records, err := s.ListRemediations(t.Context(), host.ID)
	if err != nil || len(records) != 1 || !records[0].FinishedAt.IsZero() {
		t.Fatalf("pending release has a finish time: %+v, %v", records, err)
	}
	mustBackupExec(t, s, `UPDATE audit_logs SET created_at='2020-01-01 00:00:00' WHERE operation_id=?`, r.OperationID)
	before := time.Now().UTC().Truncate(time.Second)
	if err := s.FinishRemediation(t.Context(), r.OperationID, "success"); err != nil {
		t.Fatal(err)
	}
	records, err = s.ListRemediations(t.Context(), host.ID)
	if err != nil || len(records) != 1 || records[0].StartedAt.Year() != 2020 || records[0].FinishedAt.Before(before) || records[0].FinishedAt.After(time.Now()) || records[0].FinishedAt.Location() != time.UTC {
		t.Fatalf("wrong release time: %+v, %v", records, err)
	}
}
