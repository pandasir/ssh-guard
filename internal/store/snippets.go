package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"ssh-guard/internal/crypto"
)

const MaxSnippetCommandBytes = 16 * 1024

type SnippetScope string

const (
	SnippetGlobal SnippetScope = "global"
	SnippetHost   SnippetScope = "host"
	SnippetGroup  SnippetScope = "group"
)

type Snippet struct {
	ID      int64
	Title   string
	Tags    []string
	Scope   SnippetScope
	HostID  int64
	GroupID int64
}

func (s Snippet) AppliesTo(host Host) bool {
	switch s.Scope {
	case SnippetGlobal:
		return true
	case SnippetHost:
		return s.HostID > 0 && s.HostID == host.ID
	case SnippetGroup:
		return s.GroupID > 0 && s.GroupID == host.GroupID
	default:
		return false
	}
}

var ErrInvalidSnippet = errors.New("命令片段的标题、标签、作用域或内容无效")

func ValidateSnippetCommand(command []byte) error {
	if bytes.ContainsAny(command, "\n\t") {
		return ErrInvalidSnippet
	}
	return ValidateScript(command)
}

// ValidateScript accepts line breaks and indentation only for the SSH exec
// path. Terminal drafts and history always require a single command line.
func ValidateScript(command []byte) error {
	if len(command) > MaxSnippetCommandBytes || len(bytes.TrimSpace(command)) == 0 || !utf8.Valid(command) {
		return ErrInvalidSnippet
	}
	for len(command) > 0 {
		r, size := utf8.DecodeRune(command)
		if (unicode.IsControl(r) && r != '\n' && r != '\t') || r == '\u2028' || r == '\u2029' {
			return ErrInvalidSnippet
		}
		command = command[size:]
	}
	return nil
}

func normalizeSnippet(s Snippet, allowOrphan bool) (Snippet, error) {
	s.Title = strings.TrimSpace(s.Title)
	if s.ID < 0 || !validLabel(s.Title, 256) || len(s.Tags) > 16 || s.HostID < 0 || s.GroupID < 0 {
		return Snippet{}, ErrInvalidSnippet
	}
	switch s.Scope {
	case SnippetGlobal:
		if s.HostID != 0 || s.GroupID != 0 {
			return Snippet{}, ErrInvalidSnippet
		}
	case SnippetHost:
		if s.GroupID != 0 || (s.HostID == 0 && !allowOrphan) {
			return Snippet{}, ErrInvalidSnippet
		}
	case SnippetGroup:
		if s.HostID != 0 || (s.GroupID == 0 && !allowOrphan) {
			return Snippet{}, ErrInvalidSnippet
		}
	default:
		return Snippet{}, ErrInvalidSnippet
	}
	tags := make([]string, 0, len(s.Tags))
	for _, raw := range s.Tags {
		tag := strings.TrimSpace(raw)
		if !validLabel(tag, 64) {
			return Snippet{}, ErrInvalidSnippet
		}
		if !containsFold(tags, tag) {
			tags = append(tags, tag)
		}
	}
	s.Tags = tags
	return s, nil
}

func validLabel(s string, maxBytes int) bool {
	return s != "" && len(s) <= maxBytes && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}

func containsFold(labels []string, want string) bool {
	for _, label := range labels {
		if strings.EqualFold(label, want) {
			return true
		}
	}
	return false
}

const snippetColumns = "id, title, tags, scope, COALESCE(host_id,0), COALESCE(group_id,0)"
const insertSnippet = `INSERT INTO snippets
	(id,title,tags,scope,host_id,group_id,enc_cmd_dek,enc_cmd_data)
	VALUES (NULLIF(?,0),?,?,?,NULLIF(?,0),NULLIF(?,0),?,?)`

func scanSnippet(row interface{ Scan(...any) error }, envelope *crypto.Envelope) (Snippet, error) {
	var snippet Snippet
	var tags string
	args := []any{&snippet.ID, &snippet.Title, &tags, &snippet.Scope, &snippet.HostID, &snippet.GroupID}
	if envelope != nil {
		args = append(args, &envelope.EncDEK, &envelope.EncSecret)
	}
	if err := row.Scan(args...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Snippet{}, ErrNotFound
		}
		return Snippet{}, err
	}
	if err := json.Unmarshal([]byte(tags), &snippet.Tags); err != nil {
		return Snippet{}, ErrInvalidSnippet
	}
	return normalizeSnippet(snippet, true)
}

func (s *Store) SaveSnippet(ctx context.Context, vault *crypto.Vault, snippet Snippet, command []byte) (int64, error) {
	revision, err := vault.Revision()
	if err != nil {
		return 0, err
	}
	snippet, err = normalizeSnippet(snippet, false)
	if err != nil {
		return 0, err
	}
	if err := ValidateScript(command); err != nil {
		return 0, err
	}
	tags, err := json.Marshal(snippet.Tags)
	if err != nil {
		return 0, err
	}
	envelope, err := vault.EncryptSecret(command)
	if err != nil {
		return 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	id := snippet.ID
	if id == 0 {
		result, err := tx.ExecContext(ctx, insertSnippet, 0, snippet.Title, string(tags), snippet.Scope,
			snippet.HostID, snippet.GroupID, envelope.EncDEK, envelope.EncSecret)
		if err != nil {
			return 0, err
		}
		id, err = result.LastInsertId()
		if err != nil {
			return 0, err
		}
	} else {
		result, err := tx.ExecContext(ctx, `UPDATE snippets SET title=?,tags=?,scope=?,host_id=NULLIF(?,0),
			group_id=NULLIF(?,0),enc_cmd_dek=?,enc_cmd_data=? WHERE id=?`,
			snippet.Title, string(tags), snippet.Scope, snippet.HostID, snippet.GroupID, envelope.EncDEK, envelope.EncSecret, id)
		if err := requireSnippetRow(result, err); err != nil {
			return 0, err
		}
	}
	if err := commitVaultWrite(ctx, tx, vault, revision); err != nil {
		return 0, err
	}
	return id, nil
}

func (s *Store) ListSnippets(ctx context.Context, vault *crypto.Vault) ([]Snippet, error) {
	revision, err := vault.Revision()
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+snippetColumns+" FROM snippets ORDER BY title COLLATE NOCASE, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var snippets []Snippet
	for rows.Next() {
		snippet, err := scanSnippet(rows, nil)
		if err != nil {
			return nil, err
		}
		snippets = append(snippets, snippet)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := vault.CommitAt(revision, false, ctx.Err); err != nil {
		return nil, err
	}
	return snippets, nil
}

// ReadSnippet returns an owned plaintext buffer. The caller must clear it.
func (s *Store) ReadSnippet(ctx context.Context, vault *crypto.Vault, id int64) (Snippet, []byte, error) {
	revision, err := vault.Revision()
	if err != nil {
		return Snippet{}, nil, err
	}
	var envelope crypto.Envelope
	snippet, err := scanSnippet(s.db.QueryRowContext(ctx, "SELECT "+snippetColumns+
		",enc_cmd_dek,enc_cmd_data FROM snippets WHERE id=?", id), &envelope)
	if err != nil {
		return Snippet{}, nil, err
	}
	command, err := vault.DecryptSecret(&envelope)
	if err == nil {
		err = ValidateScript(command)
	}
	if err == nil {
		err = vault.CommitAt(revision, false, ctx.Err)
	}
	if err != nil {
		crypto.Zeroize(command)
		return Snippet{}, nil, err
	}
	return snippet, command, nil
}

func (s *Store) DeleteSnippet(ctx context.Context, vault *crypto.Vault, id int64) error {
	revision, err := vault.Revision()
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "DELETE FROM snippets WHERE id=?", id)
	if err := requireSnippetRow(result, err); err != nil {
		return err
	}
	return commitVaultWrite(ctx, tx, vault, revision)
}

func requireSnippetRow(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return ErrNotFound
	}
	return err
}
