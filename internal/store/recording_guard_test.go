package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestRecordingSourceUpgradeLeavesExistingRoutesUnknown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "recordings.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	legacy := &Store{db: db}
	mustBackupExec(t, legacy, legacySchema)
	for _, migration := range migrations[:23] {
		mustBackupExec(t, legacy, migration)
	}
	mustBackupExec(t, legacy, `PRAGMA user_version = 23;
		INSERT INTO recordings (id,host_id,host_name,file_path,started_at,ended_at,format,enc_dek)
		VALUES ('old', 1, 'original', 'old.cast.enc', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, 'encrypted', 'wrapped')`)
	upgraded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	rec, err := upgraded.GetRecording("old")
	if err != nil || rec.SourceTag != "" || rec.EncDEK != "wrapped" || rec.HostID != 1 {
		t.Fatal("legacy recording acquired a source binding or lost its key", err)
	}
}
