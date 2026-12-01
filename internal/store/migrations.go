package store

import (
	"context"
	"fmt"
)

var migrations = []string{inventorySchema, localAgentSchema, interactiveAuthSchema, upstreamProxySchema, forwardRulesSchema, keepAliveSchema, bastionJumpSuiteSchema}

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
