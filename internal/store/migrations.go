package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

var migrations = []string{inventorySchema, localAgentSchema, interactiveAuthSchema, upstreamProxySchema, forwardRulesSchema, keepAliveSchema, bastionJumpSuiteSchema, recordingGuardSchema, auditCertificateSchema, recordingRetentionSchema, guardBuiltinActionsSchema, sftpAuditOwnerSchema, snippetsSchema, quickUnlockSchema, removeQuickUnlockSchema, highlightSchema, hostRecordingSchema, highlightDimSchema, workspaceSchema, jumpServerSchema, tunnelStartupSchema, aiSettingsSchema, inventoryRevisionSchema(), recordingSourceSchema, hostMemorySchema}

// Keep a generation even when the encrypted row is absent. An old enable
// dialog cannot recreate memory after a clear or a trust removal/re-add.
const hostMemorySchema = `
ALTER TABLE hosts ADD COLUMN memory_generation INTEGER NOT NULL DEFAULT 0;
CREATE TABLE ai_host_memory (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	host_id INTEGER NOT NULL UNIQUE REFERENCES hosts(id) ON DELETE CASCADE,
	revision INTEGER NOT NULL CHECK (revision > 0),
	enc_memory_dek TEXT NOT NULL CHECK (enc_memory_dek <> ''),
	enc_memory_data TEXT NOT NULL CHECK (enc_memory_data <> '')
);
-- A data-only replacement must invalidate lightweight reference checks too.
-- Master password rotation touches only the wrapper and keeps the revision.
CREATE TRIGGER invalidate_replaced_memory AFTER UPDATE OF enc_memory_data ON ai_host_memory
WHEN OLD.revision = NEW.revision AND OLD.enc_memory_data <> NEW.enc_memory_data
BEGIN
	UPDATE ai_host_memory SET revision = revision + 1 WHERE id = NEW.id;
END;
CREATE TRIGGER clear_memory_after_identity_edit
AFTER UPDATE OF address, port, username ON hosts
WHEN OLD.address <> NEW.address OR OLD.port <> NEW.port OR OLD.username <> NEW.username
BEGIN
	DELETE FROM ai_host_memory WHERE host_id = OLD.id;
	UPDATE hosts SET memory_generation = memory_generation + 1 WHERE id = OLD.id;
END;
CREATE TRIGGER clear_memory_after_trust_removal
AFTER DELETE ON known_hosts
BEGIN
	DELETE FROM ai_host_memory WHERE host_id = OLD.host_id;
	UPDATE hosts SET memory_generation = memory_generation + 1 WHERE id = OLD.host_id;
END;
CREATE TRIGGER clear_memory_after_trust_change
AFTER UPDATE ON known_hosts
WHEN OLD.host_id <> NEW.host_id OR OLD.address <> NEW.address OR OLD.port <> NEW.port
	OR OLD.key_type <> NEW.key_type OR OLD.fingerprint <> NEW.fingerprint OR OLD.public_key_b64 <> NEW.public_key_b64
BEGIN
	DELETE FROM ai_host_memory WHERE host_id = OLD.host_id;
	UPDATE hosts SET memory_generation = memory_generation + 1 WHERE id = OLD.host_id;
END;
`

// Existing recordings cannot be attributed to today's route retroactively.
const recordingSourceSchema = `
ALTER TABLE recordings ADD COLUMN source_tag TEXT NOT NULL DEFAULT '';
`

// Inventory changes must invalidate snapshots in every open client, including
// changes made by cascades. Audit and command history writes are independent.
func inventoryRevisionSchema() string {
	var schema strings.Builder
	schema.WriteString(`
CREATE TABLE inventory_revision (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	revision INTEGER NOT NULL CHECK (revision > 0)
);
INSERT INTO inventory_revision VALUES (1, 1);
`)
	for _, table := range []string{"hosts", "host_groups", "host_jumps", "known_hosts", "ssh_keys"} {
		for _, event := range []string{"INSERT", "UPDATE", "DELETE"} {
			fmt.Fprintf(&schema, `CREATE TRIGGER inventory_%s_%s AFTER %s ON %s
BEGIN
	UPDATE inventory_revision SET revision = revision + 1 WHERE id = 1;
END;
`, table, event, event, table)
		}
	}
	return schema.String()
}

const aiSettingsSchema = `
CREATE TABLE ai_settings (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	revision INTEGER NOT NULL DEFAULT 0 CHECK (revision >= 0),
	enc_config_dek TEXT NOT NULL DEFAULT '',
	enc_config_data TEXT NOT NULL DEFAULT '',
	enc_key_dek TEXT NOT NULL DEFAULT '',
	enc_key_data TEXT NOT NULL DEFAULT '',
	CHECK ((enc_config_dek = '') = (enc_config_data = '')),
	CHECK ((enc_key_dek = '') = (enc_key_data = ''))
);
INSERT INTO ai_settings (id) VALUES (1);
CREATE TABLE ai_source_policies (
	id INTEGER PRIMARY KEY,
	host_id INTEGER UNIQUE REFERENCES hosts(id) ON DELETE CASCADE,
	group_id INTEGER UNIQUE REFERENCES host_groups(id) ON DELETE CASCADE,
	enc_policy_dek TEXT NOT NULL CHECK (enc_policy_dek <> ''),
	enc_policy_data TEXT NOT NULL CHECK (enc_policy_data <> ''),
	CHECK ((host_id IS NULL) <> (group_id IS NULL))
);
CREATE TRIGGER ai_host_policy_removed BEFORE DELETE ON hosts
WHEN EXISTS (SELECT 1 FROM ai_source_policies WHERE host_id = OLD.id)
BEGIN
	UPDATE ai_settings SET revision = revision + 1;
END;
CREATE TRIGGER ai_group_policy_removed BEFORE DELETE ON host_groups
WHEN EXISTS (SELECT 1 FROM ai_source_policies WHERE group_id = OLD.id)
BEGIN
	UPDATE ai_settings SET revision = revision + 1;
END;
`

const tunnelStartupSchema = `
ALTER TABLE forward_rules ADD COLUMN auto_start INTEGER NOT NULL DEFAULT 0 CHECK (auto_start IN (0, 1));
`

const jumpServerSchema = `
ALTER TABLE hosts ADD COLUMN is_jumpserver INTEGER NOT NULL DEFAULT 0
	CHECK (is_jumpserver IN (0, 1) AND is_jumpserver <= is_bastion);
CREATE TABLE jumpserver_bookmarks (
	bastion_id INTEGER NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	address TEXT NOT NULL CHECK (length(trim(address)) > 0),
	asset_group TEXT NOT NULL,
	alias TEXT NOT NULL,
	favorite INTEGER NOT NULL CHECK (favorite IN (0, 1)),
	manual INTEGER NOT NULL CHECK (manual IN (0, 1)),
	CHECK (favorite OR manual OR alias <> ''),
	PRIMARY KEY (bastion_id, name, address, asset_group)
) WITHOUT ROWID;
CREATE TRIGGER clear_jumpserver_bookmarks_after_identity_edit
AFTER UPDATE OF address, port, username, is_jumpserver ON hosts
WHEN OLD.is_jumpserver = 1 AND (OLD.address <> NEW.address OR OLD.port <> NEW.port
	OR OLD.username <> NEW.username OR NEW.is_jumpserver = 0)
BEGIN
	DELETE FROM jumpserver_bookmarks WHERE bastion_id = NEW.id;
END;
`

const workspaceSchema = `
CREATE TABLE workspaces (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	revision INTEGER NOT NULL DEFAULT 1,
	enc_layout_dek TEXT NOT NULL,
	enc_layout_data TEXT NOT NULL
);
CREATE TABLE command_history (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	host_id INTEGER NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
	created_at INTEGER NOT NULL,
	enc_cmd_dek TEXT NOT NULL,
	enc_cmd_data TEXT NOT NULL
);
CREATE INDEX command_history_by_host ON command_history(host_id, id DESC);
CREATE TRIGGER clear_history_after_endpoint_edit
AFTER UPDATE OF address, port, username ON hosts
WHEN OLD.address <> NEW.address OR OLD.port <> NEW.port OR OLD.username <> NEW.username
BEGIN
	DELETE FROM command_history WHERE host_id = NEW.id;
END;
`

func (s *Store) migrate() error {
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	// Serialize version reads and writes across processes opening the vault.
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer conn.ExecContext(ctx, "ROLLBACK")

	var version int
	if err := conn.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version < 0 || version > len(migrations) {
		return fmt.Errorf("unsupported database schema version %d", version)
	}
	if version == 0 {
		if _, err := conn.ExecContext(ctx, legacySchema); err != nil {
			return err
		}
	}
	for i := version; i < len(migrations); i++ {
		if _, err := conn.ExecContext(ctx, migrations[i]); err != nil {
			return fmt.Errorf("schema version %d: %w", i+1, err)
		}
		if i == 9 {
			if err := backfillRecordingRetentionTimes(ctx, conn); err != nil {
				return fmt.Errorf("backfill recording times: %w", err)
			}
		}
		if _, err := conn.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			return err
		}
	}
	_, err = conn.ExecContext(ctx, "COMMIT")
	return err
}

const inventorySchema = `
CREATE TABLE host_groups (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL COLLATE NOCASE UNIQUE CHECK (length(trim(name)) > 0)
);

CREATE TABLE tags (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL COLLATE NOCASE UNIQUE CHECK (length(trim(name)) > 0)
);

CREATE TABLE ssh_keys (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL COLLATE NOCASE UNIQUE CHECK (length(trim(name)) > 0),
	enc_secret_dek TEXT NOT NULL CHECK (enc_secret_dek <> ''),
	enc_secret_data TEXT NOT NULL CHECK (enc_secret_data <> ''),
	enc_pass_dek TEXT NOT NULL DEFAULT '',
	enc_pass_data TEXT NOT NULL DEFAULT '',
	CHECK ((enc_pass_dek = '') = (enc_pass_data = ''))
);

ALTER TABLE hosts ADD COLUMN group_id INTEGER REFERENCES host_groups(id) ON DELETE SET NULL;
ALTER TABLE hosts ADD COLUMN ssh_key_id INTEGER REFERENCES ssh_keys(id) ON DELETE RESTRICT;
ALTER TABLE hosts ADD COLUMN route_pending INTEGER NOT NULL DEFAULT 0 CHECK (route_pending IN (0, 1));

CREATE TABLE host_tags (
	host_id INTEGER NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
	tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
	PRIMARY KEY (host_id, tag_id)
);
CREATE INDEX host_tags_by_tag ON host_tags(tag_id);

CREATE TABLE host_jumps (
	host_id INTEGER NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
	position INTEGER NOT NULL CHECK (position >= 0),
	jump_id INTEGER NOT NULL REFERENCES hosts(id) ON DELETE RESTRICT,
	PRIMARY KEY (host_id, position),
	UNIQUE (host_id, jump_id),
	CHECK (host_id <> jump_id)
);
CREATE INDEX host_jumps_by_jump ON host_jumps(jump_id);

ALTER TABLE known_hosts ADD COLUMN address TEXT NOT NULL DEFAULT '';
ALTER TABLE known_hosts ADD COLUMN port INTEGER NOT NULL DEFAULT 0;
UPDATE known_hosts
SET address = (SELECT address FROM hosts WHERE id = host_id),
    port = (SELECT port FROM hosts WHERE id = host_id)
WHERE EXISTS (SELECT 1 FROM hosts WHERE id = host_id);

CREATE TRIGGER clear_host_key_after_endpoint_edit
AFTER UPDATE OF address, port ON hosts
WHEN OLD.address <> NEW.address OR OLD.port <> NEW.port
BEGIN
	DELETE FROM known_hosts WHERE host_id = NEW.id;
END;
`

const localAgentSchema = `
ALTER TABLE hosts ADD COLUMN agent_provider TEXT NOT NULL DEFAULT '' CHECK (agent_provider IN ('', 'openssh', 'pageant'));
ALTER TABLE hosts ADD COLUMN agent_pipe TEXT NOT NULL DEFAULT '';
`

const interactiveAuthSchema = `
ALTER TABLE hosts ADD COLUMN keyboard_interactive INTEGER NOT NULL DEFAULT 0 CHECK (keyboard_interactive IN (0, 1));
UPDATE hosts SET keyboard_interactive = 1 WHERE auth_type = 'password';
`

const upstreamProxySchema = `
ALTER TABLE hosts ADD COLUMN proxy_kind TEXT NOT NULL DEFAULT '' CHECK (proxy_kind IN ('', 'http', 'socks5'));
ALTER TABLE hosts ADD COLUMN proxy_address TEXT NOT NULL DEFAULT '';
`

const forwardRulesSchema = `
CREATE TABLE forward_rules (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	host_id INTEGER NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
	kind TEXT NOT NULL CHECK (kind IN ('local', 'remote', 'dynamic')),
	listen_address TEXT NOT NULL,
	target_address TEXT NOT NULL DEFAULT '',
	UNIQUE (host_id, kind, listen_address, target_address)
);
CREATE INDEX forward_rules_by_host ON forward_rules(host_id);
`

const keepAliveSchema = `
ALTER TABLE hosts ADD COLUMN keep_alive_seconds INTEGER NOT NULL DEFAULT 0 CHECK (keep_alive_seconds BETWEEN 0 AND 3600);
`

const bastionJumpSuiteSchema = `
ALTER TABLE hosts ADD COLUMN route_mode TEXT NOT NULL DEFAULT 'tcp_jump' CHECK (route_mode IN ('tcp_jump', 'pty_jump', 'proxy_command'));
ALTER TABLE hosts ADD COLUMN is_bastion INTEGER NOT NULL DEFAULT 0 CHECK (is_bastion IN (0, 1));
ALTER TABLE hosts ADD COLUMN forward_agent INTEGER NOT NULL DEFAULT 0 CHECK (forward_agent IN (0, 1));
ALTER TABLE hosts ADD COLUMN pty_jump_config TEXT NOT NULL DEFAULT '';
ALTER TABLE hosts ADD COLUMN proxy_cmd_bin TEXT NOT NULL DEFAULT '';
ALTER TABLE hosts ADD COLUMN proxy_cmd_args TEXT NOT NULL DEFAULT '[]';
ALTER TABLE hosts ADD COLUMN enc_pty_secret_dek TEXT NOT NULL DEFAULT '';
ALTER TABLE hosts ADD COLUMN enc_pty_secret_data TEXT NOT NULL DEFAULT '';
ALTER TABLE hosts ADD COLUMN enc_pty_totp_dek TEXT NOT NULL DEFAULT '';
ALTER TABLE hosts ADD COLUMN enc_pty_totp_data TEXT NOT NULL DEFAULT '';
`

const recordingGuardSchema = `
ALTER TABLE recordings ADD COLUMN format TEXT NOT NULL DEFAULT 'cast';
ALTER TABLE recordings ADD COLUMN enc_dek TEXT NOT NULL DEFAULT '';
ALTER TABLE recordings ADD COLUMN state TEXT NOT NULL DEFAULT 'complete';

CREATE TABLE guard_rules (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	action TEXT NOT NULL CHECK (action IN ('block', 'confirm')),
	enc_pattern_dek TEXT NOT NULL,
	enc_pattern_data TEXT NOT NULL
);
CREATE TABLE guard_rule_exceptions (
	host_id INTEGER NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
	rule_id TEXT NOT NULL,
	PRIMARY KEY (host_id, rule_id)
);
`

const auditCertificateSchema = `
ALTER TABLE ssh_keys ADD COLUMN certificate TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_logs ADD COLUMN operation_id TEXT;
ALTER TABLE audit_logs ADD COLUMN session_id TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_logs ADD COLUMN batch_id TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_logs ADD COLUMN item_id TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_logs ADD COLUMN remote_path TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_logs ADD COLUMN target_path TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_logs ADD COLUMN bytes_transferred INTEGER NOT NULL DEFAULT 0;
ALTER TABLE audit_logs ADD COLUMN result TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_logs ADD COLUMN reason TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_logs ADD COLUMN requested_mode TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX audit_logs_operation_id ON audit_logs(operation_id) WHERE operation_id IS NOT NULL;
CREATE INDEX audit_logs_time_id ON audit_logs(created_at DESC, id DESC);
CREATE INDEX audit_logs_host_event_time ON audit_logs(host_id, event_type, created_at DESC, id DESC);
`

const recordingRetentionSchema = `
ALTER TABLE recordings ADD COLUMN retention_ended_ns INTEGER NOT NULL DEFAULT 0;
CREATE INDEX recording_retention_order ON recordings(retention_ended_ns, id);
CREATE TABLE recording_retention (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	enabled INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
	days INTEGER NOT NULL DEFAULT 0 CHECK (days >= 0),
	max_bytes INTEGER NOT NULL DEFAULT 0 CHECK (max_bytes >= 0)
);
INSERT INTO recording_retention (id) VALUES (1);
`

const guardBuiltinActionsSchema = `
CREATE TABLE guard_builtin_actions (
	rule_id TEXT PRIMARY KEY,
	action TEXT NOT NULL CHECK (action IN ('block','confirm'))
);
`

const sftpAuditOwnerSchema = `
ALTER TABLE audit_logs ADD COLUMN operation_owner TEXT NOT NULL DEFAULT '';
CREATE INDEX audit_pending_owner ON audit_logs(operation_owner, result) WHERE result='pending';
`

const snippetsSchema = `
CREATE TABLE snippets (
	id INTEGER PRIMARY KEY,
	title TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 256),
	tags TEXT NOT NULL,
	scope TEXT NOT NULL CHECK (scope IN ('global','host','group')),
	host_id INTEGER REFERENCES hosts(id) ON DELETE SET NULL,
	group_id INTEGER REFERENCES host_groups(id) ON DELETE SET NULL,
	enc_cmd_dek TEXT NOT NULL CHECK (length(enc_cmd_dek) > 0),
	enc_cmd_data TEXT NOT NULL CHECK (length(enc_cmd_data) > 0),
	CHECK ((scope = 'host' OR host_id IS NULL) AND (scope = 'group' OR group_id IS NULL))
);
CREATE INDEX snippets_host ON snippets(host_id) WHERE host_id IS NOT NULL;
CREATE INDEX snippets_group ON snippets(group_id) WHERE group_id IS NOT NULL;
`

// Keep the migration used by the development build so its version remains valid.
const quickUnlockSchema = `
CREATE TABLE vault_quick_unlock (
	id TEXT PRIMARY KEY CHECK (length(id) = 32),
	local_scope TEXT NOT NULL,
	boot TEXT NOT NULL,
	verified_ns INTEGER NOT NULL CHECK (verified_ns > 0),
	biometry TEXT NOT NULL,
	sealed BLOB NOT NULL,
	state TEXT NOT NULL CHECK (state IN ('pending', 'active', 'revoked'))
);
CREATE UNIQUE INDEX vault_quick_unlock_active ON vault_quick_unlock(local_scope) WHERE state = 'active';
`

const removeQuickUnlockSchema = `DROP TABLE IF EXISTS vault_quick_unlock;`

const highlightSchema = `
ALTER TABLE hosts ADD COLUMN highlight_scheme TEXT NOT NULL DEFAULT '' CHECK (highlight_scheme IN ('', 'linux', 'logs', 'network', 'off'));

CREATE TABLE tag_highlight_schemes (
	tag_id INTEGER PRIMARY KEY REFERENCES tags(id) ON DELETE CASCADE,
	scheme_id TEXT NOT NULL CHECK (scheme_id IN ('linux', 'logs', 'network', 'off'))
);

CREATE TABLE highlight_rules (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL CHECK (length(trim(name)) > 0),
	pattern TEXT NOT NULL CHECK (length(trim(pattern)) > 0),
	match_mode TEXT NOT NULL DEFAULT 'literal' CHECK (match_mode IN ('literal', 'regex')),
	ignore_case INTEGER NOT NULL DEFAULT 0 CHECK (ignore_case IN (0, 1)),
	scheme_scope TEXT NOT NULL DEFAULT 'all' CHECK (scheme_scope IN ('all', 'linux', 'logs', 'network')),
	color_slot TEXT NOT NULL DEFAULT 'warning',
	bold INTEGER NOT NULL DEFAULT 0 CHECK (bold IN (0, 1)),
	italic INTEGER NOT NULL DEFAULT 0 CHECK (italic IN (0, 1)),
	underline INTEGER NOT NULL DEFAULT 0 CHECK (underline IN (0, 1)),
	override_fg INTEGER NOT NULL DEFAULT 0 CHECK (override_fg IN (0, 1)),
	priority INTEGER NOT NULL DEFAULT 0,
	enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1))
);
`

// hostRecordingSchema stores the per-host recording opt-out. The flag is
// negative so that the zero value of old rows, old backups and old Host JSON
// keeps the historical behavior: every session is recorded.
const hostRecordingSchema = `
ALTER TABLE hosts ADD COLUMN recording_disabled INTEGER NOT NULL DEFAULT 0 CHECK (recording_disabled IN (0, 1));
`

const highlightDimSchema = `
ALTER TABLE highlight_rules ADD COLUMN dim INTEGER NOT NULL DEFAULT 0 CHECK (dim IN (0, 1));
`

func backfillRecordingRetentionTimes(ctx context.Context, conn *sql.Conn) error {
	var after string
	for {
		rows, err := conn.QueryContext(ctx, `SELECT id,started_at,ended_at FROM recordings WHERE id > ? ORDER BY id LIMIT 32`, after)
		if err != nil {
			return err
		}
		type row struct {
			id      string
			started time.Time
			ended   sql.NullTime
		}
		var batch []row
		for rows.Next() {
			var item row
			if err := rows.Scan(&item.id, &item.started, &item.ended); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, item)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, item := range batch {
			ended := item.started
			if item.ended.Valid {
				ended = item.ended.Time
			}
			if _, err := conn.ExecContext(ctx, `UPDATE recordings SET retention_ended_ns=? WHERE id=?`, ended.UnixNano(), item.id); err != nil {
				return err
			}
			after = item.id
		}
		if len(batch) < 32 {
			return nil
		}
	}
}
