package store

import (
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAuditExportSnapshotDoesNotBlockAuditWrites(t *testing.T) {
	s := backupTestStore(t)
	_, err := s.db.Exec(`WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<150)
		INSERT INTO audit_logs(event_type,remote_path,created_at)
		SELECT 'SFTP_UPLOAD',printf('/file/%03d',x),'2026-01-01 12:00:00' FROM n`)
	if err != nil {
		t.Fatal(err)
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	done := make(chan error, 1)
	go func() {
		err := s.writeAuditSnapshot(t.Context(), AuditFilter{Event: "SFTP_UPLOAD"}, writer, "ndjson")
		writer.CloseWithError(err)
		done <- err
	}()

	stream := json.NewDecoder(bufio.NewReader(reader))
	var entry exportedAudit
	if err := stream.Decode(&entry); err != nil || entry.RemotePath != "/file/150" {
		t.Fatalf("unexpected first row: %+v, %v", entry, err)
	}

	// Keep the reader open and blocked on output while the normal writer commits.
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	intent := SFTPAuditIntent{OperationID: "during-export", Event: "SFTP_UPLOAD", RemotePath: "/new"}
	if err := s.BeginSFTPAudits(ctx, []SFTPAuditIntent{intent}); err != nil {
		t.Fatalf("export blocked a new audit intent: %v", err)
	}
	if err := s.FinishSFTPAudit(intent.OperationID, "complete", "", 10); err != nil {
		t.Fatalf("export blocked the audit outcome: %v", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE audit_logs SET remote_path='/updated' WHERE remote_path='/file/001'`); err != nil {
		t.Fatal(err)
	}

	count := 1
	for {
		err := stream.Decode(&entry)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		count++
		if path := fmt.Sprintf("/file/%03d", 151-count); entry.RemotePath != path {
			t.Fatalf("row %d changed in the snapshot: got %q, want %q", count, entry.RemotePath, path)
		}
	}
	if err := <-done; err != nil || count != 150 {
		t.Fatalf("snapshot ended with %d rows: %v", count, err)
	}
	if stats := s.auditReader.Stats(); stats.OpenConnections != 0 {
		t.Fatalf("export kept an idle connection: %+v", stats)
	}
}

func TestAuditPagingFilteringAndRedactedExport(t *testing.T) {
	s, v, _ := backupTestSource(t)
	ctx := context.Background()
	for i := 0; i < 240; i++ {
		if _, err := s.db.Exec(`INSERT INTO audit_logs(host_id,host_name,event_type,detail,remote_path,result,bytes_transferred) VALUES(1,'=host','SFTP_UPLOAD','credential-secret','/remote%path','complete',42)`); err != nil {
			t.Fatal(err)
		}
	}
	filter := AuditFilter{HostID: 1, Event: "SFTP_UPLOAD", Keyword: "%path"}
	count := 0
	seen := make(map[int64]bool)
	var cursor *AuditCursor
	for {
		page, err := s.ListAuditPage(ctx, filter, cursor)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range page.Entries {
			if seen[entry.ID] {
				t.Fatalf("duplicate row %d", entry.ID)
			}
			seen[entry.ID] = true
			count++
		}
		if page.Next == nil {
			break
		}
		cursor = page.Next
	}
	if count != 240 {
		t.Fatalf("got %d matching records", count)
	}
	dir := t.TempDir()
	for _, format := range []string{"csv", "ndjson"} {
		path := filepath.Join(dir, "export."+format)
		if err := s.ExportAudit(ctx, v, filter, path, format, false); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte("credential-secret")) {
			t.Fatal("sensitive legacy detail exported")
		}
		if info, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
			t.Fatalf("permissions: %v", err)
		}
		if format == "csv" {
			records, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
			if err != nil {
				t.Fatal(err)
			}
			if len(records) != 241 || records[1][1] != "'=host" {
				t.Fatalf("CSV records or escaping: %d %q", len(records), records[1][1])
			}
		} else {
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			if len(lines) != 240 {
				t.Fatalf("NDJSON records=%d", len(lines))
			}
			var value map[string]any
			if err := json.Unmarshal([]byte(lines[0]), &value); err != nil || value["host"] != "=host" {
				t.Fatalf("NDJSON: %+v %v", value, err)
			}
		}
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if err := s.ExportAudit(cancelled, v, filter, path, format, true); err == nil {
			t.Fatal("cancelled export succeeded")
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(after, raw) {
			t.Fatal("cancelled export changed target")
		}
	}
}

func TestAuditDateAndEventFilters(t *testing.T) {
	s := backupTestStore(t)
	for _, entry := range []struct {
		host        int
		event, date string
	}{
		{1, "SFTP_UPLOAD", "2026-01-01 12:00:00"},
		{1, "SFTP_UPLOAD", "2026-01-02 12:00:00"},
		{1, "SFTP_DOWNLOAD", "2026-01-01 13:00:00"},
		{2, "SFTP_UPLOAD", "2026-01-01 14:00:00"},
	} {
		if _, err := s.db.Exec(`INSERT INTO audit_logs(host_id,event_type,created_at) VALUES(?,?,?)`, entry.host, entry.event, entry.date); err != nil {
			t.Fatal(err)
		}
	}
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	page, err := s.ListAuditPage(context.Background(), AuditFilter{HostID: 1, Event: "SFTP_UPLOAD", From: from, Until: from.AddDate(0, 0, 1)}, nil)
	if err != nil || len(page.Entries) != 1 {
		t.Fatalf("filtered entries: %+v %v", page, err)
	}
}
