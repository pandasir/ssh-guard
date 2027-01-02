package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode"

	"ssh-guard/internal/crypto"
)

var (
	ErrAISettingsChanged  = errors.New("AI 设置已变更，请重新打开设置")
	ErrAIKeyTargetChanged = errors.New("服务地址已变更，请重新输入或清除 API Key")
	errInvalidAISettings  = errors.New("AI 设置无效")
)

// AISettings describes one snapshot. Only the global configuration belongs
// in its JSON envelope. The optional key and source policies use separate DEKs.
type AISettings struct {
	Revision int64 `json:"-"`
	Policy   string
	BaseURL  string
	Model    string
	HasKey   bool             `json:"-"`
	Hosts    map[int64]string `json:"-"`
	Groups   map[int64]string `json:"-"`
	// A request reads only its source policies. Saving that subset as a
	// complete configuration would remove restrictions on unrelated hosts.
	scoped bool
}

type aiSourcePolicy struct {
	HostID, GroupID int64
	Policy          string
}

func validAIPolicy(policy string) bool {
	return policy == "disabled" || policy == "local-only" || policy == "allow"
}

func readAIConfig(ctx context.Context, tx *sql.Tx, vault *crypto.Vault, unlock uint64) (AISettings, crypto.Envelope, error) {
	if err := checkVaultWrite(ctx, tx, vault, unlock); err != nil {
		return AISettings{}, crypto.Envelope{}, err
	}
	var settings AISettings
	var config, key crypto.Envelope
	err := tx.QueryRowContext(ctx, `SELECT revision,enc_config_dek,enc_config_data,enc_key_dek,enc_key_data
		FROM ai_settings WHERE id=1`).Scan(&settings.Revision, &config.EncDEK, &config.EncSecret, &key.EncDEK, &key.EncSecret)
	if err != nil {
		return AISettings{}, crypto.Envelope{}, err
	}
	settings.HasKey = key.EncDEK != ""
	if config.EncDEK == "" {
		settings.Policy = "disabled"
		return settings, key, nil
	}
	plain, err := vault.DecryptSecret(&config)
	if err != nil {
		return AISettings{}, crypto.Envelope{}, err
	}
	defer crypto.Zeroize(plain)
	if json.Unmarshal(plain, &settings) != nil || !validAIPolicy(settings.Policy) {
		return AISettings{}, crypto.Envelope{}, crypto.ErrCorruptedCipher
	}
	return settings, key, nil
}

func (s *Store) AISettings(ctx context.Context, vault *crypto.Vault) (AISettings, error) {
	settings, _, err := s.readAISettings(ctx, vault, nil, false)
	return settings, err
}

// AISettingsForRoute reads only the policies needed for an expanded route or
// fleet. An empty route is a local terminal and needs just the global config.
func (s *Store) AISettingsForRoute(ctx context.Context, vault *crypto.Vault, route []Host) (AISettings, []HostLabel, error) {
	return s.readAISettings(ctx, vault, route, true)
}

func (s *Store) readAISettings(ctx context.Context, vault *crypto.Vault, route []Host, scoped bool) (AISettings, []HostLabel, error) {
	unlock, err := vault.Revision()
	if err != nil {
		return AISettings{}, nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return AISettings{}, nil, err
	}
	defer tx.Rollback()
	settings, _, err := readAIConfig(ctx, tx, vault, unlock)
	if err != nil {
		return AISettings{}, nil, err
	}
	settings.scoped = scoped
	settings.Hosts = make(map[int64]string)
	settings.Groups = make(map[int64]string)
	var groups []HostLabel
	if !scoped || len(route) > 0 {
		groups, err = settings.readPolicies(ctx, tx, vault, route)
		if err != nil {
			return AISettings{}, nil, err
		}
	}
	if err := vault.CommitAt(unlock, false, ctx.Err); err != nil {
		return AISettings{}, nil, err
	}
	return settings, groups, nil
}

func (settings *AISettings) readPolicies(ctx context.Context, tx *sql.Tx, vault *crypto.Vault, route []Host) ([]HostLabel, error) {
	query := `SELECT COALESCE(host_id,0), COALESCE(group_id,0), enc_policy_dek, enc_policy_data FROM ai_source_policies`
	var groups []HostLabel
	var args []any
	if settings.scoped {
		hostIDs := make([]int64, 0, len(route))
		groupIDs := make(map[int64]bool)
		for _, h := range route {
			if h.ID > 0 {
				hostIDs = append(hostIDs, h.ID)
			}
			if h.GroupID != 0 {
				groupIDs[h.GroupID] = true
			}
		}
		var err error
		groups, err = aiRouteGroups(ctx, tx, groupIDs)
		if err != nil {
			return nil, err
		}
		ancestors := make([]int64, len(groups))
		for i, group := range groups {
			ancestors[i] = group.ID
		}
		hostsJSON, _ := json.Marshal(hostIDs)
		groupsJSON, _ := json.Marshal(ancestors)
		query += ` WHERE host_id IN (SELECT value FROM json_each(?)) OR group_id IN (SELECT value FROM json_each(?))`
		args = []any{string(hostsJSON), string(groupsJSON)}
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var host, group int64
		var env crypto.Envelope
		if err := rows.Scan(&host, &group, &env.EncDEK, &env.EncSecret); err != nil {
			return nil, err
		}
		plain, err := vault.DecryptSecret(&env)
		if err != nil {
			return nil, err
		}
		var item aiSourcePolicy
		err = json.Unmarshal(plain, &item)
		crypto.Zeroize(plain)
		if err != nil || item.HostID != host || item.GroupID != group || !validAIPolicy(item.Policy) {
			return nil, crypto.ErrCorruptedCipher
		}
		if host > 0 {
			settings.Hosts[host] = item.Policy
		} else {
			settings.Groups[group] = item.Policy
		}
	}
	return groups, rows.Err()
}

// AIGroupKey uses the least rune in each SimpleFold cycle, matching EqualFold
// even for Greek final sigma and the Kelvin sign. SQLite NOCASE folds ASCII only.
func AIGroupKey(name string) string {
	return strings.Map(func(r rune) rune {
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				return next
			}
			r = next
		}
	}, name)
}

func aiRouteGroups(ctx context.Context, tx *sql.Tx, ids map[int64]bool) ([]HostLabel, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	// Index path components once for every selected group. Retain all IDs
	// with a matching path because different spellings can carry stricter rules.
	selected := make([]int64, 0, len(ids))
	for id := range ids {
		selected = append(selected, id)
	}
	paths := make(map[string]bool, len(ids))
	found := 0
	err := readInventoryRows(ctx, tx, `SELECT name FROM host_groups WHERE id IN (SELECT value FROM json_each(?))`, selected, func(rows *sql.Rows) error {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		found++
		path := AIGroupKey(name)
		for path != "" && !paths[path] {
			paths[path] = true
			slash := strings.LastIndexByte(path, '/')
			if slash < 0 {
				break
			}
			path = path[:slash]
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if found != len(ids) {
		return nil, ErrAISettingsChanged
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,name FROM host_groups`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var groups []HostLabel
	for rows.Next() {
		var group HostLabel
		if err := rows.Scan(&group.ID, &group.Name); err != nil {
			return nil, err
		}
		if paths[AIGroupKey(group.Name)] {
			groups = append(groups, group)
		}
	}
	return groups, rows.Err()
}

// CheckAIRevision validates a previously resolved policy without opening its
// envelopes. Policy updates and removals bump revision in the same transaction.
func (s *Store) CheckAIRevision(ctx context.Context, vault *crypto.Vault, revision int64) error {
	unlock, err := vault.Revision()
	if err != nil {
		return err
	}
	// Both singleton rows come from the same read snapshot. No envelopes
	// or separate transaction are needed on this per-request path.
	var stored crypto.VaultMeta
	var current int64
	err = s.db.QueryRowContext(ctx, `SELECT v.salt_b64, v.verifier_b64, a.revision
		FROM vault_meta v JOIN ai_settings a ON a.id=v.id WHERE v.id=1`).
		Scan(&stored.SaltBase64, &stored.VerifierBase64, &current)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrVaultChanged
	}
	if err != nil {
		return err
	}
	active, err := vault.MetadataAt(unlock)
	if err != nil {
		return err
	}
	if active != stored {
		return ErrVaultChanged
	}
	if current != revision {
		return ErrAISettingsChanged
	}
	return ctx.Err()
}

// AIKey returns caller-owned bytes for the exact service that was reviewed.
// The caller must zero the key after the request, including on failure.
func (s *Store) AIKey(ctx context.Context, vault *crypto.Vault, settings AISettings) ([]byte, error) {
	unlock, err := vault.Revision()
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	current, key, err := readAIConfig(ctx, tx, vault, unlock)
	if err != nil {
		return nil, err
	}
	if current.Revision != settings.Revision || current.BaseURL != settings.BaseURL || current.HasKey != settings.HasKey {
		return nil, ErrAISettingsChanged
	}
	var secret []byte
	if current.HasKey {
		bound, err := vault.DecryptSecret(&key)
		if err != nil {
			return nil, err
		}
		address, value, ok := bytes.Cut(bound, []byte{0})
		if !ok || string(address) != current.BaseURL || len(value) == 0 {
			crypto.Zeroize(bound)
			return nil, crypto.ErrCorruptedCipher
		}
		crypto.Zeroize(address)
		secret = value
	}
	if err := vault.CommitAt(unlock, false, ctx.Err); err != nil {
		crypto.Zeroize(secret)
		return nil, err
	}
	return secret, nil
}

// SaveAISettings replaces one revision atomically. BaseURL is the canonical
// endpoint used by the transport. A blank key preserves the current binding
// only when the caller keeps that endpoint and has not requested removal.
func (s *Store) SaveAISettings(ctx context.Context, vault *crypto.Vault, settings AISettings, key []byte, clearKey bool) error {
	unlock, err := vault.Revision()
	if err != nil {
		return err
	}
	if settings.scoped || !validAIPolicy(settings.Policy) || settings.Revision < 0 ||
		(settings.Policy != "disabled" && (settings.BaseURL == "" || settings.Model == "")) ||
		(settings.BaseURL != "" && !validLabel(settings.BaseURL, 64<<10)) ||
		(settings.Model != "" && !validLabel(settings.Model, 64<<10)) ||
		(len(key) != 0 && (clearKey || settings.BaseURL == "" || bytes.ContainsAny(key, "\x00\r\n"))) {
		return errInvalidAISettings
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Acquire the SQLite write lock before reading the old key binding.
	result, err := tx.ExecContext(ctx, `UPDATE ai_settings SET revision=revision+1 WHERE id=1 AND revision=?`, settings.Revision)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrAISettingsChanged
	}
	current, credential, err := readAIConfig(ctx, tx, vault, unlock)
	if err != nil {
		return err
	}
	switch {
	case clearKey:
		credential = crypto.Envelope{}
	case len(key) > 0:
		bound := make([]byte, len(settings.BaseURL)+1+len(key))
		copy(bound, settings.BaseURL)
		copy(bound[len(settings.BaseURL)+1:], key)
		env, err := vault.EncryptSecret(bound)
		crypto.Zeroize(bound)
		if err != nil {
			return err
		}
		credential = *env
	case current.HasKey && settings.BaseURL != current.BaseURL:
		return ErrAIKeyTargetChanged
	}
	config, err := encryptAIRecord(vault, settings)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE ai_settings SET enc_config_dek=?,enc_config_data=?,enc_key_dek=?,enc_key_data=? WHERE id=1`,
		config.EncDEK, config.EncSecret, credential.EncDEK, credential.EncSecret); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM ai_source_policies`); err != nil {
		return err
	}
	for host, policy := range settings.Hosts {
		if err := saveAISourcePolicy(ctx, tx, vault, aiSourcePolicy{HostID: host, Policy: policy}); err != nil {
			return err
		}
	}
	for group, policy := range settings.Groups {
		if err := saveAISourcePolicy(ctx, tx, vault, aiSourcePolicy{GroupID: group, Policy: policy}); err != nil {
			return err
		}
	}
	return commitVaultWrite(ctx, tx, vault, unlock)
}

func encryptAIRecord(vault *crypto.Vault, value any) (*crypto.Envelope, error) {
	plain, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	defer crypto.Zeroize(plain)
	return vault.EncryptSecret(plain)
}

func saveAISourcePolicy(ctx context.Context, tx *sql.Tx, vault *crypto.Vault, item aiSourcePolicy) error {
	if !validAIPolicy(item.Policy) || (item.HostID <= 0 && item.GroupID <= 0) {
		return errInvalidAISettings
	}
	env, err := encryptAIRecord(vault, item)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO ai_source_policies (host_id,group_id,enc_policy_dek,enc_policy_data)
		VALUES (NULLIF(?,0),NULLIF(?,0),?,?)`, item.HostID, item.GroupID, env.EncDEK, env.EncSecret)
	return err
}
