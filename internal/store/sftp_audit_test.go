package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestSFTPAuditRecoveryHonorsLiveOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vault.db")
	one, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	intent := SFTPAuditIntent{OperationID: "operation", SessionID: "session", Event: "SFTP_UPLOAD", RemotePath: "/remote"}
	if err := one.BeginSFTPAudits(context.Background(), []SFTPAuditIntent{intent}); err != nil {
		t.Fatal(err)
	}
	two, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	logs, err := two.ListAuditLogs(20)
	if err != nil || len(logs) != 1 || logs[0].Result != "pending" {
		t.Fatalf("live operation recovered: %+v %v", logs, err)
	}
	if err := two.Close(); err != nil {
		t.Fatal(err)
	}
	// Simulate process death without allowing the in-flight operation to settle.
	if err := one.db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := one.auditLock.Close(); err != nil {
		t.Fatal(err)
	}
	three, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer three.Close()
	logs, err = three.ListAuditLogs(20)
	if err != nil || len(logs) != 1 || logs[0].Result != "unknown" || logs[0].Reason != "interrupted" {
		t.Fatalf("stale operation not recovered: %+v %v", logs, err)
	}
}

func TestCloseWaitsForAcceptedSFTPAudit(t *testing.T) {
	s := backupTestStore(t)
	if err := s.BeginSFTPAudits(context.Background(), []SFTPAuditIntent{{OperationID: "active", Event: "SFTP_UPLOAD"}}); err != nil {
		t.Fatal(err)
	}
	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	select {
	case err := <-closed:
		t.Fatalf("store closed before operation settled: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	if err := s.FinishSFTPAudit("active", "complete", "", 1); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("store did not close")
	}
}

func TestAuditOwnerWaitsForTransportCleanup(t *testing.T) {
	s := backupTestStore(t)
	if err := s.BeginSFTPAudits(context.Background(), []SFTPAuditIntent{{OperationID: "active", Event: "SFTP_UPLOAD"}}); err != nil {
		t.Fatal(err)
	}
	transportDone := make(chan struct{})
	if err := s.FinishSFTPAudit("active", "unknown", "remote_result_unknown", 0, transportDone); err != nil {
		t.Fatal(err)
	}
	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	select {
	case err := <-closed:
		t.Fatalf("owner released while transport active: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(transportDone)
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("owner remained locked after cleanup")
	}
}

func TestSFTPAuditBatchIntentIsAtomic(t *testing.T) {
	s := backupTestStore(t)
	intent := SFTPAuditIntent{OperationID: "same", Event: "SFTP_UPLOAD"}
	if err := s.BeginSFTPAudits(context.Background(), []SFTPAuditIntent{intent, intent}); err == nil {
		t.Fatal("duplicate accepted")
	}
	logs, err := s.ListAuditLogs(20)
	if err != nil || len(logs) != 0 {
		t.Fatalf("partial intent persisted: %+v %v", logs, err)
	}
}
