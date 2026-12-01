package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
)

func makeV110Database(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(legacySchema); err != nil {
		t.Fatal(err)
	}
	for _, migration := range migrations[:7] {
		if _, err := db.Exec(migration); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`PRAGMA user_version = 7;
INSERT INTO hosts (id, name, address, username, auth_type) VALUES (1, 'old', 'example.org', 'ops', 'password');
INSERT INTO recordings (id, host_id, host_name, file_path, started_at) VALUES ('old', 1, 'old', '/old.cast', CURRENT_TIMESTAMP);
INSERT INTO ssh_keys (id, name, enc_secret_dek, enc_secret_data) VALUES (1, 'old key', 'wrapped', 'ciphertext');
UPDATE hosts SET ssh_key_id = 1 WHERE id = 1;
INSERT INTO audit_logs (host_id, host_name, event_type, detail) VALUES (1, 'old', 'CONNECT', 'legacy');`); err != nil {
		t.Fatal(err)
	}
}

func TestV120MigrationPreservesV110Data(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vault.db")
	makeV110Database(t, path)
	for i := 0; i < 2; i++ {
		st, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		host, err := st.GetHost(1)
		if err != nil || !host.GuardEnabled || host.Name != "old" {
			t.Fatalf("host changed: %+v, %v", host, err)
		}
		if host.SSHKeyID != 1 {
			t.Fatalf("shared key reference changed: %d", host.SSHKeyID)
		}
		key, err := st.GetSSHKey(1)
		if err != nil || key.Name != "old key" || key.Secret.EncDEK != "wrapped" {
			t.Fatalf("shared key changed: %+v, %v", key, err)
		}
		logs, err := st.ListAuditLogs(10)
		if err != nil || len(logs) == 0 || logs[0].Detail != "legacy" {
			t.Fatalf("audit log changed: %+v, %v", logs, err)
		}
		var format, wrapped, state, path string
		err = st.db.QueryRow("SELECT format, enc_dek, state, file_path FROM recordings WHERE id = 'old'").Scan(&format, &wrapped, &state, &path)
		if err != nil || format != "cast" || wrapped != "" || state != "complete" || path != "/old.cast" {
			t.Fatalf("recording changed: %q %q %q %q %v", format, wrapped, state, path, err)
		}
		var endedNS int64
		if err := st.db.QueryRow("SELECT retention_ended_ns FROM recordings WHERE id='old'").Scan(&endedNS); err != nil || endedNS <= 0 {
			t.Fatalf("legacy retention time: %d %v", endedNS, err)
		}
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAuditOperationIDIsUnique(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "vault.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.db.Exec("INSERT INTO audit_logs (event_type, operation_id, result) VALUES ('SFTP_UPLOAD', 'op-1', 'pending')"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec("UPDATE audit_logs SET result = 'complete' WHERE operation_id = 'op-1'"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec("INSERT INTO audit_logs (event_type, operation_id) VALUES ('SFTP_UPLOAD', 'op-1')"); err == nil {
		t.Fatal("duplicate operation ID was accepted")
	}
	var count int
	var result string
	if err := st.db.QueryRow("SELECT count(*), max(result) FROM audit_logs WHERE operation_id = 'op-1'").Scan(&count, &result); err != nil || count != 1 || result != "complete" {
		t.Fatalf("unexpected operation result: %d %q %v", count, result, err)
	}
}

func TestV120MigrationFailureRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vault.db")
	makeV110Database(t, path)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE guard_rules (id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if st, err := Open(path); err == nil {
		st.Close()
		t.Fatal("expected migration failure")
	}
	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 7 {
		t.Fatalf("version after failed migration: %d, %v", version, err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM pragma_table_info('recordings') WHERE name = ?", "format").Scan(&count); err != nil || count != 0 {
		t.Fatal(fmt.Errorf("partial migration persisted: count=%d: %v", count, err))
	}
}
