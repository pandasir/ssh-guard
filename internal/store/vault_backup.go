package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/privatefile"
)

const (
	backupRecordLimit        = 65536
	backupGroup              = "group"
	backupTag                = "tag"
	backupKey                = "key"
	backupMachine            = "host"
	backupJumpServerBookmark = "jumpserver_bookmark"
	backupTrust              = "trust"
	backupForward            = "forward"
	backupSnippetKind        = "snippet"
	backupTagHighlightKind   = "tag_highlight"
	backupHighlightRuleKind  = "highlight_rule"
)

type backupRecord struct {
	Kind string          `json:"kind"`
	Data json.RawMessage `json:"data"`
}

type backupHost struct {
	Host      Host
	Secret    crypto.Envelope
	Pass      crypto.Envelope
	PTYSecret crypto.Envelope `json:",omitempty"`
	PTYTOTP   crypto.Envelope `json:",omitempty"`
}

type backupSnippet struct {
	Snippet Snippet
	Command crypto.Envelope
}

// ExportVault publishes a new file only after verifying its complete encrypted
// contents. The private staging file resides on the destination filesystem.
func (s *Store) ExportVault(ctx context.Context, vault *crypto.Vault, password, destination string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	revision, err := vault.Revision()
	if err != nil {
		return err
	}
	destination, err = filepath.Abs(destination)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(destination); err == nil {
		return fmt.Errorf("备份目标已存在，请选择新文件名：%w", os.ErrExist)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tx, err := s.auditReader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var hasCertificate, hasSnippets, hasHighlight, hasJumpServer bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ssh_keys WHERE certificate <> ''),
		EXISTS(SELECT 1 FROM snippets),
		EXISTS(SELECT 1 FROM highlight_rules) OR EXISTS(SELECT 1 FROM tag_highlight_schemes),
		EXISTS(SELECT 1 FROM hosts WHERE is_jumpserver = 1)`).
		Scan(&hasCertificate, &hasSnippets, &hasHighlight, &hasJumpServer); err != nil {
		return err
	}
	version := byte(1)
	switch {
	case hasJumpServer:
		version = 5
	case hasHighlight:
		version = 4
	case hasSnippets:
		version = 3
	case hasCertificate:
		version = 2
	}
	backup, err := crypto.NewBackupCipherVersion(password, version)
	if err != nil {
		return err
	}
	defer backup.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	staging := filepath.Join(filepath.Dir(destination), ".ssh-guard-backup-"+rand.Text())
	file, err := privatefile.Create(staging, true)
	if err != nil {
		return err
	}
	defer os.Remove(staging)
	defer file.Close()
	out, err := backup.Writer(file)
	if err != nil {
		return err
	}
	count := 0
	err = writeVaultSnapshot(ctx, tx, vault, backup.Wrap, func(kind string, value any) error {
		count++
		if count > backupRecordLimit {
			return errors.New("记录数量超出备份格式上限")
		}
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		defer crypto.Zeroize(data)
		line, err := json.Marshal(backupRecord{Kind: kind, Data: data})
		if err != nil {
			return err
		}
		defer crypto.Zeroize(line)
		return out.Record(line)
	})
	if err != nil {
		return err
	}
	// Release the read snapshot before syncing and verifying the output.
	if err := tx.Rollback(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := backup.Verify(backupInput{ctx, file}); err != nil {
		return backupReadError(ctx, err)
	}
	if err := file.Close(); err != nil {
		return err
	}
	return vault.CommitAt(revision, false, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return privatefile.Publish(staging, destination, false)
	})
}

type backupInput struct {
	ctx context.Context
	io.Reader
}

func (r backupInput) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func backupReadError(ctx context.Context, err error) error {
	if cancel := ctx.Err(); cancel != nil {
		return cancel
	}
	return err
}

func writeVaultSnapshot(ctx context.Context, tx *sql.Tx, source, destination *crypto.Vault, emit func(string, any) error) error {
	var err error
	for _, kind := range []string{backupGroup, backupTag} {
		table := "host_groups"
		if kind == backupTag {
			table = "tags"
		}
		err := visitSnapshotRows(ctx, tx, "SELECT id, name FROM "+table+" ORDER BY id", func(r *sql.Rows) error {
			var label HostLabel
			if err := r.Scan(&label.ID, &label.Name); err != nil {
				return err
			}
			return emit(kind, label)
		})
		if err != nil {
			return err
		}
	}
	err = visitSnapshotRows(ctx, tx, "SELECT id, name, enc_secret_dek, enc_secret_data, enc_pass_dek, enc_pass_data, certificate FROM ssh_keys ORDER BY id", func(r *sql.Rows) error {
		var key SSHKey
		if err := r.Scan(&key.ID, &key.Name, &key.Secret.EncDEK, &key.Secret.EncSecret, &key.Pass.EncDEK, &key.Pass.EncSecret, &key.Certificate); err != nil {
			return err
		}
		if err := rewrapCredentials(source, destination, &key.Secret, &key.Pass); err != nil {
			return err
		}
		return emit(backupKey, key)
	})
	if err != nil {
		return err
	}
	err = visitSnapshotRows(ctx, tx, hostFullQuery+" ORDER BY h.id", func(r *sql.Rows) error {
		h, err := scanHost(r)
		if err != nil {
			return err
		}
		item := backupHost{Host: *h,
			Secret:    crypto.Envelope{EncDEK: h.EncSecretDEK, EncSecret: h.EncSecretData},
			Pass:      crypto.Envelope{EncDEK: h.EncPassDEK, EncSecret: h.EncPassData},
			PTYSecret: crypto.Envelope{EncDEK: h.EncPTYSecretDEK, EncSecret: h.EncPTYSecretData},
			PTYTOTP:   crypto.Envelope{EncDEK: h.EncPTYTOTPDEK, EncSecret: h.EncPTYTOTPData},
		}
		item.Host.AgentPipe, item.Host.KnownHostFP = "", ""
		if err := rewrapCredentials(source, destination, &item.Secret, &item.Pass); err != nil {
			return err
		}
		if err := rewrapCredentials(source, destination, &item.PTYSecret, &item.PTYTOTP); err != nil {
			return err
		}
		return emit(backupMachine, item)
	})
	if err != nil {
		return err
	}
	err = visitSnapshotRows(ctx, tx, listJumpServerBookmarks, func(r *sql.Rows) error {
		bookmark, err := scanJumpServerBookmark(r)
		if err != nil {
			return err
		}
		return emit(backupJumpServerBookmark, bookmark)
	})
	if err != nil {
		return err
	}
	err = visitSnapshotRows(ctx, tx, "SELECT host_id, address, port, key_type, fingerprint, public_key_b64, trusted_at FROM known_hosts ORDER BY host_id", func(r *sql.Rows) error {
		var pin KnownHost
		if err := r.Scan(&pin.HostID, &pin.Address, &pin.Port, &pin.KeyType, &pin.Fingerprint, &pin.PublicKeyBase64, &pin.TrustedAt); err != nil {
			return err
		}
		return emit(backupTrust, pin)
	})
	if err != nil {
		return err
	}
	err = visitSnapshotRows(ctx, tx, "SELECT id, host_id, kind, listen_address, target_address FROM forward_rules ORDER BY id", func(r *sql.Rows) error {
		var rule ForwardRule
		if err := r.Scan(&rule.ID, &rule.HostID, &rule.Kind, &rule.Listen, &rule.Target); err != nil {
			return err
		}
		return emit(backupForward, rule)
	})
	if err != nil {
		return err
	}
	err = visitSnapshotRows(ctx, tx, "SELECT "+snippetColumns+",enc_cmd_dek,enc_cmd_data FROM snippets ORDER BY id", func(r *sql.Rows) error {
		var command crypto.Envelope
		snippet, err := scanSnippet(r, &command)
		if err != nil {
			return err
		}
		command, err = source.Rewrap(command, destination)
		if err != nil {
			return err
		}
		return emit(backupSnippetKind, backupSnippet{Snippet: snippet, Command: command})
	})
	if err != nil {
		return err
	}
	err = visitSnapshotRows(ctx, tx, "SELECT tag_id, scheme_id FROM tag_highlight_schemes ORDER BY tag_id", func(r *sql.Rows) error {
		var item TagHighlightScheme
		if err := r.Scan(&item.TagID, &item.SchemeID); err != nil {
			return err
		}
		return emit(backupTagHighlightKind, item)
	})
	if err != nil {
		return err
	}
	return visitSnapshotRows(ctx, tx, `SELECT id, name, pattern, match_mode, ignore_case, scheme_scope, color_slot,
		bold, italic, underline, dim, override_fg, priority, enabled FROM highlight_rules ORDER BY id`, func(r *sql.Rows) error {
		rule, err := scanHighlightRule(r)
		if err != nil {
			return err
		}
		return emit(backupHighlightRuleKind, rule)
	})
}

func visitSnapshotRows(ctx context.Context, tx *sql.Tx, query string, visit func(*sql.Rows) error) error {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := visit(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func rewrapCredentials(source, destination *crypto.Vault, secret, pass *crypto.Envelope) error {
	var err error
	*secret, err = source.Rewrap(*secret, destination)
	if err != nil {
		return err
	}
	*pass, err = source.Rewrap(*pass, destination)
	return err
}
