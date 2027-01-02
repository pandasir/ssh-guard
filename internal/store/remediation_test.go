package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
)

func remediationRecord() RemediationAudit {
	return RemediationAudit{Kind: "save", TaskID: "task", SessionID: "session", OperationID: "publish", Version: 2, Step: 1,
		Path: "/etc/nginx/conf.d/backend.conf", BackupPath: "/private/backup-1", ConfigPath: "/etc/nginx/nginx.conf",
		BeforeDigest: strings.Repeat("a", 64), AfterDigest: strings.Repeat("b", 64), Service: "nginx.service", Upstream: "api-b",
		Port: 8102, PreviousPort: 8002, Mode: 0640, UID: 101, GID: 202, LogPath: "/var/log/access.log", Route: "/v1/check", WindowSeconds: 60, MinRequests: 3}
}

func remediationStore(t *testing.T) (*Store, Host) {
	t.Helper()
	s, _, host := backupTestSource(t)
	if err := s.UpsertKnownHost(&KnownHost{HostID: host.ID, Address: host.Address, Port: host.Port, Fingerprint: "fixture", KeyType: "fixture", PublicKeyBase64: "fixture"}); err != nil {
		t.Fatal(err)
	}
	host.KnownHostFP = "fixture"
	return s, host
}

func TestRemediationAuditRecoveryAndIdentity(t *testing.T) {
	s, host := remediationStore(t)
	var filename string
	if err := s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&filename); err != nil {
		t.Fatal(err)
	}
	r := remediationRecord()
	if err := s.BeginRemediation(t.Context(), host, r); err != nil {
		t.Fatal(err)
	}
	altered := r
	altered.BackupPath = "/different"
	if err := s.ClaimRemediationFile(t.Context(), host, altered); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("wrong backup accepted: %v", err)
	}
	if err := s.ClaimRemediationFile(t.Context(), host, r); err != nil {
		t.Fatal(err)
	}
	if err := s.ClaimRemediationFile(t.Context(), host, r); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("duplicate file claim: %v", err)
	}
	other, err := Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	records, err := other.ListRemediations(t.Context(), host.ID)
	if err != nil || len(records) != 1 || records[0].Status != "pending" {
		t.Fatal(records, err)
	}
	if err := other.FinishRemediation(t.Context(), r.OperationID, "success"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("wrong owner completed operation", err)
	}
	retry := r
	retry.OperationID = "new-attempt"
	retry.Version++
	if err := other.BeginRemediation(t.Context(), host, retry); !errors.Is(err, ErrRemediationUnresolved) {
		t.Fatal("pending action replayed", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	records, err = reopened.ListRemediations(t.Context(), host.ID)
	if err != nil || len(records) != 1 || records[0].Status != "unknown" || records[0].StartedAt.IsZero() {
		t.Fatal(records, err)
	}
	want := r
	want.Status, want.StartedAt, want.HostID = "unknown", records[0].StartedAt, host.ID
	if records[0] != want {
		t.Fatalf("lost recovery metadata: %+v", records[0])
	}
	if err := reopened.BeginRemediation(t.Context(), host, retry); !errors.Is(err, ErrRemediationUnresolved) {
		t.Fatal("unresolved operation replayed", err)
	}
	for _, kind := range []string{"inspect", "status", "verify"} {
		read := retry
		read.Kind, read.TaskID, read.OperationID = kind, "check-"+kind, kind
		if err := reopened.BeginRemediation(t.Context(), host, read); err != nil {
			t.Fatal(err)
		}
		if err := reopened.FinishRemediation(t.Context(), kind, "success"); err != nil {
			t.Fatal(err)
		}
	}
	if err := reopened.ResolveRemediation(t.Context(), host, r.OperationID, "success"); err != nil {
		t.Fatal(err)
	}
	if err := reopened.ResolveRemediation(t.Context(), host, r.OperationID, "failed"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("overwrote reconciliation", err)
	}
	if err := reopened.BeginRemediation(t.Context(), host, retry); err != nil {
		t.Fatal(err)
	}
	if err := reopened.FinishRemediation(t.Context(), retry.OperationID, "success"); err != nil {
		t.Fatal(err)
	}
	if err := reopened.FinishRemediation(t.Context(), retry.OperationID, "failed"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("duplicate completion", err)
	}
	if err := reopened.UpsertKnownHost(&KnownHost{HostID: host.ID, Fingerprint: "changed", KeyType: "fixture", PublicKeyBase64: "changed"}); err != nil {
		t.Fatal(err)
	}
	if got, err := reopened.ListRemediations(t.Context(), host.ID); err != nil || len(got) != 0 {
		t.Fatal("records crossed trust change", got, err)
	}
	logs, err := reopened.ListAuditLogs(20)
	if err != nil || len(logs) < 6 {
		t.Fatal(err, len(logs))
	}
	for _, log := range logs {
		if log.EventType == "AI_REMEDIATION" && (strings.Contains(log.Detail, host.Address) || strings.Contains(log.Detail, "fixture") || strings.Contains(log.Detail, "command")) {
			t.Fatalf("unapproved metadata: %+v", log)
		}
	}
}

func TestRemediationRejectsInvalidAndReplayedOperations(t *testing.T) {
	s, host := remediationStore(t)
	r := remediationRecord()
	for _, edit := range []func(*RemediationAudit){
		func(r *RemediationAudit) { r.Kind = "save; other" }, func(r *RemediationAudit) { r.Service = "nginx --anything" },
		func(r *RemediationAudit) { r.Path = "/etc/../secret" }, func(r *RemediationAudit) { r.BackupPath = r.Path },
		func(r *RemediationAudit) { r.BeforeDigest = "raw configuration" }, func(r *RemediationAudit) { r.Route = "/path?key=private" },
		func(r *RemediationAudit) { r.Mode = 04777 }, func(r *RemediationAudit) { r.Step = 13 },
	} {
		fake := r
		edit(&fake)
		if err := s.BeginRemediation(t.Context(), host, fake); !errors.Is(err, ErrRemediationInvalid) {
			t.Fatalf("invalid intent accepted: %+v, %v", fake, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.BeginRemediation(ctx, host, r); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled operation accepted: %v", err)
	}
	r.Kind = "reload"
	if err := s.BeginRemediation(t.Context(), host, r); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginRemediation(t.Context(), host, r); err == nil {
		t.Fatal("same request accepted twice")
	}
	changed := r
	changed.Service = "unapproved"
	if err := s.ClaimRemediationCommand(t.Context(), host, changed); err == nil {
		t.Fatal("changed service accepted")
	}
	if err := s.ClaimRemediationCommand(t.Context(), host, r); err != nil {
		t.Fatal(err)
	}
	if err := s.ClaimRemediationCommand(t.Context(), host, r); err == nil {
		t.Fatal("duplicate service action")
	}
	if err := s.FinishRemediation(t.Context(), r.OperationID, "unknown"); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveRemediation(t.Context(), host, r.OperationID, "success"); err == nil {
		t.Fatal("service status alone cannot prove prior reload")
	}
	r.Kind, r.OperationID, r.Service, r.Version = "restart", "retry", "nginx", 3
	if err := s.BeginRemediation(t.Context(), host, r); !errors.Is(err, ErrRemediationUnresolved) {
		t.Fatal("unknown reload escalated to restart", err)
	}
	r.Kind = "inspect"
	if _, err := s.db.Exec("PRAGMA query_only=ON"); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginRemediation(t.Context(), host, r); err == nil {
		t.Fatal("audit write failure ignored")
	}
}
