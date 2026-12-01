package store

import (
	"bufio"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/privatefile"
)

type exportedAudit struct {
	Time       string `json:"time"`
	Host       string `json:"host"`
	Event      string `json:"event"`
	Severity   string `json:"severity"`
	RemotePath string `json:"remote_path,omitempty"`
	TargetPath string `json:"target_path,omitempty"`
	Mode       string `json:"mode,omitempty"`
	Bytes      int64  `json:"bytes"`
	Result     string `json:"result,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

func auditCSVText(s string) string {
	trimmed := strings.TrimLeft(s, " \t\r\n")
	if (len(trimmed) > 0 && strings.ContainsRune("=+-@", rune(trimmed[0]))) || strings.HasPrefix(s, "\t") || strings.HasPrefix(s, "\r") || strings.HasPrefix(s, "\n") {
		return "'" + s
	}
	return s
}

// ExportAudit writes a consistent, redacted snapshot to a private staging file.
func (s *Store) ExportAudit(ctx context.Context, vault *crypto.Vault, filter AuditFilter, destination, format string, overwrite bool) error {
	if ctx == nil || vault == nil || (format != "csv" && format != "ndjson") {
		return errors.New("无效的审计导出请求")
	}
	revision, err := vault.Revision()
	if err != nil {
		return err
	}
	destination, err = filepath.Abs(destination)
	if err != nil {
		return err
	}
	var original os.FileInfo
	if info, err := os.Lstat(destination); err == nil {
		if !overwrite || !info.Mode().IsRegular() {
			return errors.New("导出目标不可覆盖")
		}
		original = info
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	staging := filepath.Join(filepath.Dir(destination), ".ssh-guard-audit-"+rand.Text())
	file, err := privatefile.Create(staging, false)
	if err != nil {
		return err
	}
	defer os.Remove(staging)
	defer file.Close()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	out := bufio.NewWriter(file)
	var csvWriter *csv.Writer
	var jsonWriter *json.Encoder
	if format == "csv" {
		csvWriter = csv.NewWriter(out)
		if err := csvWriter.Write([]string{"time", "host", "event", "severity", "remote_path", "target_path", "mode", "bytes", "result", "reason"}); err != nil {
			return err
		}
	} else {
		jsonWriter = json.NewEncoder(out)
	}
	var cursor *AuditCursor
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		page, err := auditPage(ctx, tx, filter, cursor)
		if err != nil {
			return err
		}
		for _, entry := range page.Entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			item := exportedAudit{Time: entry.CreatedAt.UTC().Format(time.RFC3339), Host: entry.HostName, Event: entry.EventType, Severity: entry.Severity, RemotePath: entry.RemotePath, TargetPath: entry.TargetPath, Mode: entry.RequestedMode, Bytes: entry.BytesTransferred, Result: entry.Result, Reason: entry.Reason}
			if csvWriter != nil {
				values := []string{item.Time, item.Host, item.Event, item.Severity, item.RemotePath, item.TargetPath, item.Mode, strconv.FormatInt(item.Bytes, 10), item.Result, item.Reason}
				for i := range values {
					values[i] = auditCSVText(values[i])
				}
				if err := csvWriter.Write(values); err != nil {
					return err
				}
			} else if err := jsonWriter.Encode(item); err != nil {
				return err
			}
		}
		if page.Next == nil {
			break
		}
		cursor = page.Next
	}
	if csvWriter != nil {
		csvWriter.Flush()
		if err := csvWriter.Error(); err != nil {
			return err
		}
	}
	if err := out.Flush(); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return vault.CommitAt(revision, false, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if original != nil {
			current, err := os.Lstat(destination)
			if err != nil || !current.Mode().IsRegular() || !os.SameFile(original, current) {
				return fmt.Errorf("导出目标已发生变化")
			}
		}
		return privatefile.Publish(staging, destination, overwrite)
	})
}
