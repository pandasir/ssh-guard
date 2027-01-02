package store

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"time"
	"unicode"

	"ssh-guard/internal/crypto"
)

const HistoryLimit = 256
const MaxHistoryBytes = 4096

// Filter before encryption and again when displaying older records. A leading
// space is the familiar shell convention for opting out of history per line.
var sensitiveCommand = regexp.MustCompile(`(?i)(password|passwd|passphrase|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|authorization|bearer\s|credential|cookie|://[^/\s]+:[^/\s]+@|` +
	`\b(?:export|read|setenv|login|chpasswd|sshpass|auth|apikey|otp|totp)\b|(?:^|\s)(?:-p|-u|--pass|--auth|--user)(?:\s|=|\S)|(?:^|\s)[A-Za-z_][A-Za-z_0-9]*=|-----BEGIN)`)

func HistoryEligible(cmd []byte) bool {
	return len(cmd) > 0 && len(cmd) <= MaxHistoryBytes && bytes.IndexFunc(cmd, unicode.IsSpace) != 0 &&
		ValidateSnippetCommand(cmd) == nil && !sensitiveCommand.Match(cmd)
}

type HistoryEntry struct {
	ID      int64
	When    time.Time
	Command []byte
}

func ClearHistoryBuffers(entries []HistoryEntry) {
	for i := range entries {
		crypto.Zeroize(entries[i].Command)
	}
	clear(entries)
}

// Link writes to the identity the user was actually connected to. An edit in
// another window may already have repointed this host ID at a different user.
func (s *Store) AppendCommand(ctx context.Context, vault *crypto.Vault, host Host, cmd []byte) error {
	_, err := s.AppendCommandWithID(ctx, vault, host, cmd)
	return err
}

// AppendCommandWithID returns the committed row for one submission. An
// ineligible command or changed host has no associated history row.
func (s *Store) AppendCommandWithID(ctx context.Context, vault *crypto.Vault, host Host, cmd []byte) (int64, error) {
	if host.ID <= 0 || !HistoryEligible(cmd) {
		return 0, nil
	}
	revision, err := vault.Revision()
	if err != nil {
		return 0, err
	}
	env, err := vault.EncryptSecret(cmd)
	if err != nil {
		return 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `INSERT INTO command_history(host_id,created_at,enc_cmd_dek,enc_cmd_data)
		SELECT id,?,?,? FROM hosts WHERE id=? AND address=? AND port=? AND username=?`,
		time.Now().Unix(), env.EncDEK, env.EncSecret, host.ID, host.Address, host.Port, host.Username)
	if err != nil {
		return 0, err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return 0, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM command_history WHERE host_id=? AND id IN
		(SELECT id FROM command_history WHERE host_id=? ORDER BY id DESC LIMIT -1 OFFSET ?)`, host.ID, host.ID, HistoryLimit)
	if err != nil {
		return 0, err
	}
	if err := commitVaultWrite(ctx, tx, vault, revision); err != nil {
		return 0, err
	}
	return id, nil
}

// The caller owns the plaintext and must clear it on focus change or lock.
func (s *Store) CommandHistory(ctx context.Context, vault *crypto.Vault, host Host) ([]HistoryEntry, error) {
	return s.readCommandHistory(ctx, vault, host, nil)
}

// CommandHistoryByIDs returns only the selected, still eligible entries for
// this host identity, newest first. The caller must clear the plaintext.
func (s *Store) CommandHistoryByIDs(ctx context.Context, vault *crypto.Vault, host Host, ids []int64) ([]HistoryEntry, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return s.readCommandHistory(ctx, vault, host, ids)
}

func (s *Store) readCommandHistory(ctx context.Context, vault *crypto.Vault, host Host, ids []int64) ([]HistoryEntry, error) {
	revision, err := vault.Revision()
	if err != nil {
		return nil, err
	}
	query := `SELECT c.id,c.created_at,c.enc_cmd_dek,c.enc_cmd_data
		FROM command_history c JOIN hosts h ON h.id=c.host_id
		WHERE h.id=? AND h.address=? AND h.port=? AND h.username=?`
	args := []any{host.ID, host.Address, host.Port, host.Username}
	if ids != nil {
		encoded, err := json.Marshal(ids)
		if err != nil {
			return nil, err
		}
		query += ` AND c.id IN (SELECT value FROM json_each(?))`
		args = append(args, string(encoded))
	}
	query += ` ORDER BY c.id DESC LIMIT ?`
	rows, err := s.db.QueryContext(ctx, query, append(args, HistoryLimit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []HistoryEntry
	for rows.Next() {
		var item HistoryEntry
		var env crypto.Envelope
		var timestamp int64
		if err = rows.Scan(&item.ID, &timestamp, &env.EncDEK, &env.EncSecret); err != nil {
			break
		}
		item.When = time.Unix(timestamp, 0)
		item.Command, err = vault.DecryptSecret(&env)
		if err != nil {
			break
		}
		if !HistoryEligible(item.Command) {
			crypto.Zeroize(item.Command)
			continue
		}
		entries = append(entries, item)
	}
	if err == nil {
		err = rows.Err()
	}
	if err == nil {
		err = vault.CommitAt(revision, false, ctx.Err)
	}
	if err != nil {
		ClearHistoryBuffers(entries)
		return nil, err
	}
	return entries, nil
}

func (s *Store) DeleteCommandHistory(ctx context.Context, vault *crypto.Vault, host Host, id int64) error {
	revision, err := vault.Revision()
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `DELETE FROM command_history WHERE host_id IN
		(SELECT id FROM hosts WHERE id=? AND address=? AND port=? AND username=?) AND (?=0 OR id=?)`,
		host.ID, host.Address, host.Port, host.Username, id, id)
	if err != nil {
		return err
	}
	return commitVaultWrite(ctx, tx, vault, revision)
}
