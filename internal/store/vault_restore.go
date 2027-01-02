package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/privatefile"
	"ssh-guard/internal/sshcert"
	"ssh-guard/internal/termhighlight"

	"golang.org/x/crypto/ssh"
)

var ErrVaultNotEmpty = errors.New("本地保险库已有数据，请在全新的数据目录恢复")

// RestoreVault imports one authenticated snapshot into a pristine, locked
// store. The caller unlocks it separately with the new master password.
func (s *Store) RestoreVault(ctx context.Context, path, password, master string) error {
	if err := checkVaultEmpty(ctx, s.db); err != nil {
		return err
	}
	file, err := privatefile.OpenRegular(path)
	if err != nil {
		return err
	}
	defer file.Close()
	input := backupInput{ctx, file}
	backup, err := crypto.ReadBackupCipher(input, password)
	if err != nil {
		return backupReadError(ctx, err)
	}
	defer backup.Close()
	fresh := crypto.NewVault()
	defer fresh.Lock()
	// Authenticate the first frame before paying for a second key derivation.
	reader := backup.Reader(input)
	line, readErr := reader.Record()
	if readErr != nil && readErr != io.EOF {
		return backupReadError(ctx, readErr)
	}
	defer crypto.Zeroize(line)
	if err := ctx.Err(); err != nil {
		return err
	}
	meta, err := fresh.Setup(master)
	if err != nil {
		return err
	}
	tx, err := s.beginImmediateTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := checkVaultEmpty(ctx, tx); err != nil {
		return err
	}
	relations := make(map[int64]Host)
	for i := 0; readErr != io.EOF; i++ {
		if readErr != nil {
			return backupReadError(ctx, readErr)
		}
		if i >= backupRecordLimit {
			crypto.Zeroize(line)
			return crypto.ErrInvalidBackup
		}
		writeErr := restoreRecord(ctx, tx, backup.Wrap, fresh, line, relations, backup.Version())
		crypto.Zeroize(line)
		if writeErr != nil {
			return fmt.Errorf("备份第 %d 条记录无效：%w", i+1, writeErr)
		}
		line, readErr = reader.Record()
	}
	if err := restoreHostRelations(tx, relations); err != nil {
		return fmt.Errorf("备份主机关系无效：%w", err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO vault_meta (id, salt_b64, verifier_b64) VALUES (1, ?, ?)", meta.SaltBase64, meta.VerifierBase64); err != nil {
		return err
	}
	return tx.Commit()
}

func checkVaultEmpty(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) error {
	var occupied bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM vault_meta)
		OR EXISTS(SELECT 1 FROM hosts) OR EXISTS(SELECT 1 FROM ssh_keys)
		OR EXISTS(SELECT 1 FROM host_groups) OR EXISTS(SELECT 1 FROM tags)
		OR EXISTS(SELECT 1 FROM snippets)
		OR EXISTS(SELECT 1 FROM workspaces) OR EXISTS(SELECT 1 FROM command_history)
		OR EXISTS(SELECT 1 FROM ai_settings WHERE revision > 0) OR EXISTS(SELECT 1 FROM ai_source_policies)
		OR EXISTS(SELECT 1 FROM ai_host_memory)
		OR EXISTS(SELECT 1 FROM highlight_rules) OR EXISTS(SELECT 1 FROM tag_highlight_schemes)
		OR EXISTS(SELECT 1 FROM audit_logs) OR EXISTS(SELECT 1 FROM recordings)`).Scan(&occupied)
	if err == nil && occupied {
		return ErrVaultNotEmpty
	}
	return err
}

func decodeBackupRecord(data []byte, value any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(value); err != nil {
		return crypto.ErrInvalidBackup
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		return crypto.ErrInvalidBackup
	}
	return nil
}

func restoreRecord(ctx context.Context, tx sqlExecutor, source, destination *crypto.Vault, line []byte, relations map[int64]Host, version byte) error {
	var record backupRecord
	if err := decodeBackupRecord(line, &record); err != nil {
		return err
	}
	defer crypto.Zeroize(record.Data)
	switch record.Kind {
	case backupGroup, backupTag:
		var label HostLabel
		if err := decodeBackupRecord(record.Data, &label); err != nil || label.ID <= 0 {
			return crypto.ErrInvalidBackup
		}
		table := "host_groups"
		if record.Kind == backupTag {
			table = "tags"
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO "+table+" (id, name) VALUES (?, ?)", label.ID, label.Name)
		return err
	case backupKey:
		var key SSHKey
		if err := decodeBackupRecord(record.Data, &key); err != nil || key.ID <= 0 || key.Secret.EncSecret == "" {
			return crypto.ErrInvalidBackup
		}
		if key.Certificate != "" {
			if version < 2 {
				return crypto.ErrInvalidBackup
			}
			cert, _, err := sshcert.Parse(key.Certificate)
			if err != nil {
				return crypto.ErrInvalidBackup
			}
			secret, err := source.DecryptSecret(&key.Secret)
			if err != nil {
				return crypto.ErrInvalidBackup
			}
			defer crypto.Zeroize(secret)
			phrase, err := source.DecryptSecret(&key.Pass)
			if err != nil {
				return crypto.ErrInvalidBackup
			}
			defer crypto.Zeroize(phrase)
			var signer ssh.Signer
			if len(phrase) > 0 {
				signer, err = ssh.ParsePrivateKeyWithPassphrase(secret, phrase)
			} else {
				signer, err = ssh.ParsePrivateKey(secret)
			}
			if err == nil {
				_, err = sshcert.Pair(cert, signer)
			}
			if err != nil {
				return crypto.ErrInvalidBackup
			}
		}
		if err := restoreCredentials(source, destination, &key.Secret, &key.Pass); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO ssh_keys (id, name, enc_secret_dek, enc_secret_data, enc_pass_dek, enc_pass_data, certificate)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, key.ID, key.Name, key.Secret.EncDEK, key.Secret.EncSecret, key.Pass.EncDEK, key.Pass.EncSecret, key.Certificate)
		return err
	case backupMachine:
		var item backupHost
		if err := decodeBackupRecord(record.Data, &item); err != nil {
			return err
		}
		h := &item.Host
		if h.IsJumpServer && (version < 5 || !h.IsBastion) {
			return crypto.ErrInvalidBackup
		}
		if h.ID <= 0 || strings.TrimSpace(h.Name) == "" || strings.TrimSpace(h.Address) == "" || strings.TrimSpace(h.Username) == "" ||
			h.Port <= 0 || h.Port > 65535 || h.AgentPipe != "" || h.GroupID < 0 || h.SSHKeyID < 0 || h.CreatedAt.IsZero() || h.UpdatedAt.IsZero() {
			return crypto.ErrInvalidBackup
		}
		switch h.AuthType {
		case AuthPassword, AuthPrivateKey, AuthAgent, AuthInteractive, AuthPending:
		default:
			return errors.New("未知的主机认证类型")
		}
		switch h.RouteMode {
		case "", RouteTCPJump:
			h.RouteMode = RouteTCPJump
		case RoutePTYJump, RouteProxyCommand:
		default:
			return errors.New("未知的主机路由模式")
		}
		if h.SSHKeyID != 0 && (h.AuthType != AuthPrivateKey || item.Secret.EncSecret != "" || item.Pass.EncSecret != "") {
			return errors.New("共享密钥引用与主机认证不一致")
		}
		if err := restoreCredentials(source, destination, &item.Secret, &item.Pass); err != nil {
			return err
		}
		if err := restoreCredentials(source, destination, &item.PTYSecret, &item.PTYTOTP); err != nil {
			return err
		}
		h.EncSecretDEK, h.EncSecretData = item.Secret.EncDEK, item.Secret.EncSecret
		h.EncPassDEK, h.EncPassData = item.Pass.EncDEK, item.Pass.EncSecret
		h.EncPTYSecretDEK, h.EncPTYSecretData = item.PTYSecret.EncDEK, item.PTYSecret.EncSecret
		h.EncPTYTOTPDEK, h.EncPTYTOTPData = item.PTYTOTP.EncDEK, item.PTYTOTP.EncSecret
		if _, err := insertHost(tx, h, h.ID, h.CreatedAt, h.UpdatedAt); err != nil {
			return err
		}
		relations[h.ID] = Host{ID: h.ID, TagIDs: h.TagIDs, JumpIDs: h.JumpIDs, IsJumpServer: h.IsJumpServer}
		return nil
	case backupJumpServerBookmark:
		if version < 5 {
			return crypto.ErrInvalidBackup
		}
		var bookmark JumpServerBookmark
		if err := decodeBackupRecord(record.Data, &bookmark); err != nil || !bookmark.valid() || bookmark != bookmark.trimmed() {
			return crypto.ErrInvalidBackup
		}
		if !relations[bookmark.BastionID].IsJumpServer {
			return crypto.ErrInvalidBackup
		}
		return insertJumpServerBookmark(ctx, tx, bookmark, false)
	case backupTrust:
		var pin KnownHost
		if err := decodeBackupRecord(record.Data, &pin); err != nil {
			return err
		}
		return restorePin(ctx, tx, pin)
	case backupForward:
		var rule ForwardRule
		if err := decodeBackupRecord(record.Data, &rule); err != nil || rule.ID <= 0 || rule.HostID <= 0 || rule.Listen == "" || (rule.Kind == ForwardDynamic) != (rule.Target == "") {
			return crypto.ErrInvalidBackup
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO forward_rules (id, host_id, kind, listen_address, target_address)
			VALUES (?, ?, ?, ?, ?)`, rule.ID, rule.HostID, rule.Kind, rule.Listen, rule.Target)
		return err
	case backupSnippetKind:
		if version < 3 {
			return crypto.ErrInvalidBackup
		}
		var item backupSnippet
		if err := decodeBackupRecord(record.Data, &item); err != nil || item.Snippet.ID <= 0 {
			return crypto.ErrInvalidBackup
		}
		snippet, err := normalizeSnippet(item.Snippet, true)
		if err != nil {
			return crypto.ErrInvalidBackup
		}
		plain, err := source.DecryptSecret(&item.Command)
		defer crypto.Zeroize(plain)
		if err != nil || ValidateScript(plain) != nil {
			return crypto.ErrInvalidBackup
		}
		command, err := source.Rewrap(item.Command, destination)
		if err != nil {
			return err
		}
		tags, err := json.Marshal(snippet.Tags)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, insertSnippet, snippet.ID, snippet.Title, string(tags), snippet.Scope,
			snippet.HostID, snippet.GroupID, command.EncDEK, command.EncSecret)
		return err
	case backupTagHighlightKind:
		if version < 4 {
			return crypto.ErrInvalidBackup
		}
		var item TagHighlightScheme
		if err := decodeBackupRecord(record.Data, &item); err != nil || item.TagID <= 0 || !termhighlight.IsValidScheme(item.SchemeID) {
			return crypto.ErrInvalidBackup
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO tag_highlight_schemes (tag_id, scheme_id) VALUES (?, ?)`, item.TagID, item.SchemeID)
		return err
	case backupHighlightRuleKind:
		if version < 4 {
			return crypto.ErrInvalidBackup
		}
		var rule termhighlight.CustomRule
		if err := decodeBackupRecord(record.Data, &rule); err != nil || rule.ID <= 0 {
			return crypto.ErrInvalidBackup
		}
		rule = termhighlight.NormalizeCustomRule(rule)
		if err := termhighlight.ValidateCustomRule(rule); err != nil {
			return crypto.ErrInvalidBackup
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO highlight_rules (
				id, name, pattern, match_mode, ignore_case, scheme_scope, color_slot,
				bold, italic, underline, dim, override_fg, priority, enabled
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, rule.ID, rule.Name, rule.Pattern, rule.MatchMode, boolToInt(rule.IgnoreCase), rule.SchemeScope, rule.ColorSlot,
			boolToInt(rule.Bold), boolToInt(rule.Italic), boolToInt(rule.Underline), boolToInt(rule.Dim), boolToInt(rule.OverrideFG),
			rule.Priority, boolToInt(rule.Enabled))
		return err
	default:
		return crypto.ErrInvalidBackup
	}
}

func restoreCredentials(source, destination *crypto.Vault, secret, pass *crypto.Envelope) error {
	for _, env := range []*crypto.Envelope{secret, pass} {
		plain, err := source.DecryptSecret(env)
		crypto.Zeroize(plain)
		if err != nil {
			return err
		}
	}
	return rewrapCredentials(source, destination, secret, pass)
}

func restorePin(ctx context.Context, tx sqlExecutor, pin KnownHost) error {
	if err := checkPinnedKey(pin); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO known_hosts (host_id, address, port, key_type, fingerprint, public_key_b64, trusted_at)
		SELECT id, address, port, ?, ?, ?, ? FROM hosts WHERE id = ? AND address = ? AND port = ?`,
		pin.KeyType, pin.Fingerprint, pin.PublicKeyBase64, pin.TrustedAt, pin.HostID, pin.Address, pin.Port)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return errors.New("主机指纹与端点不一致")
	}
	return err
}

func checkPinnedKey(pin KnownHost) error {
	wire, err := base64.StdEncoding.DecodeString(pin.PublicKeyBase64)
	if err != nil {
		return crypto.ErrInvalidBackup
	}
	key, err := ssh.ParsePublicKey(wire)
	if err != nil || key.Type() != pin.KeyType || ssh.FingerprintSHA256(key) != pin.Fingerprint || pin.TrustedAt.IsZero() {
		return errors.New("主机指纹与公钥不一致")
	}
	return nil
}

func restoreHostRelations(tx sqlExecutor, hosts map[int64]Host) error {
	// A topological walk detects cycles without recursive stack growth.
	incoming := make(map[int64]int, len(hosts))
	for _, host := range hosts {
		for _, jump := range host.JumpIDs {
			if _, exists := hosts[jump]; !exists {
				return errors.New("跳板引用的主机不存在")
			}
			incoming[jump]++
		}
	}
	queue := make([]int64, 0, len(hosts))
	for id := range hosts {
		if incoming[id] == 0 {
			queue = append(queue, id)
		}
	}
	for i := 0; i < len(queue); i++ {
		host := hosts[queue[i]]
		for _, jump := range host.JumpIDs {
			incoming[jump]--
			if incoming[jump] == 0 {
				queue = append(queue, jump)
			}
		}
		if err := saveHostRelations(tx, host.ID, &host); err != nil {
			return err
		}
	}
	if len(queue) != len(hosts) {
		return errors.New("跳板引用存在环")
	}
	return nil
}
