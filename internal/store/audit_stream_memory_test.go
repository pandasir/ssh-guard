package store

import (
	"bufio"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestLargeAuditExportStreamingBoundedMemory(t *testing.T) {
	s, v, _ := backupTestSource(t)
	_, err := s.db.Exec(`WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<10000)
 INSERT INTO audit_logs(host_id,host_name,event_type,remote_path,result) SELECT 1,'stream-host','SFTP_UPLOAD','/example/path','complete' FROM n`)
	if err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	path := filepath.Join(t.TempDir(), "audit.ndjson")
	if err := s.ExportAudit(t.Context(), v, AuditFilter{Event: "SFTP_UPLOAD"}, path, "ndjson", false); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	count := 0
	for scanner.Scan() {
		count++
	}
	if err := scanner.Err(); err != nil || count != 10000 {
		t.Fatalf("exported %d rows: %v", count, err)
	}
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	if after.HeapAlloc > before.HeapAlloc+8<<20 {
		t.Fatalf("retained heap grew with history: %d bytes", after.HeapAlloc-before.HeapAlloc)
	}
}
