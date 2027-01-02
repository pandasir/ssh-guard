package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/termhighlight"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("record not found")

type AuthType string

const (
	AuthPassword    AuthType = "password"
	AuthPrivateKey  AuthType = "private_key"
	AuthPending     AuthType = "pending"
	AuthAgent       AuthType = "agent"
	AuthInteractive AuthType = "keyboard_interactive"
)

type AgentProvider string

const (
	AgentOpenSSH AgentProvider = "openssh"
	AgentPageant AgentProvider = "pageant"
)

type ProxyKind string

const (
	ProxyDirect ProxyKind = ""
	ProxyHTTP   ProxyKind = "http"
	ProxySOCKS5 ProxyKind = "socks5"
)

type RouteMode string

const (
	RouteTCPJump      RouteMode = "tcp_jump"
	RoutePTYJump      RouteMode = "pty_jump"
	RouteProxyCommand RouteMode = "proxy_command"
)

func normalizeRouteMode(mode RouteMode) RouteMode {
	if mode == "" {
		return RouteTCPJump
	}
	return mode
}

// Host represents a managed SSH target server.
// Secrets are stored strictly as envelope-encrypted strings.
type Host struct {
	ID                  int64         `json:"id"`
	Name                string        `json:"name"`
	Address             string        `json:"address"`
	Port                int           `json:"port"`
	Username            string        `json:"username"`
	AuthType            AuthType      `json:"auth_type"`
	GuardEnabled        bool          `json:"guard_enabled"`
	RecordingDisabled   bool          `json:"recording_disabled,omitempty"`
	Notes               string        `json:"notes"`
	GroupID             int64         `json:"group_id,omitempty"`
	TagIDs              []int64       `json:"tag_ids,omitempty"`
	SSHKeyID            int64         `json:"ssh_key_id,omitempty"`
	JumpIDs             []int64       `json:"jump_ids,omitempty"`
	RoutePending        bool          `json:"route_pending,omitempty"`
	AgentProvider       AgentProvider `json:"agent_provider,omitempty"`
	AgentPipe           string        `json:"agent_pipe,omitempty"`
	KeyboardInteractive bool          `json:"keyboard_interactive,omitempty"`
	ProxyKind           ProxyKind     `json:"proxy_kind,omitempty"`
	ProxyAddress        string        `json:"proxy_address,omitempty"`
	KeepAliveSeconds    int           `json:"keep_alive_seconds,omitempty"`
	RouteMode           RouteMode     `json:"route_mode,omitempty"`
	IsBastion           bool          `json:"is_bastion,omitempty"`
	IsJumpServer        bool          `json:"is_jumpserver,omitempty"`
	ForwardAgent        bool          `json:"forward_agent,omitempty"`
	PTYJumpConfig       string        `json:"pty_jump_config,omitempty"`
	ProxyCmdBin         string        `json:"proxy_cmd_bin,omitempty"`
	ProxyCmdArgs        []string      `json:"proxy_cmd_args,omitempty"`
	HighlightScheme     string        `json:"highlight_scheme,omitempty"`
	KnownHostFP         string        `json:"known_host_fp,omitempty"`
	HasSecret           bool          `json:"has_secret"`
	HasPassphrase       bool          `json:"has_passphrase"`
	HasPTYSecret        bool          `json:"has_pty_secret,omitempty"`
	HasPTYTOTP          bool          `json:"has_pty_totp,omitempty"`
	CreatedAt           time.Time     `json:"created_at"`
	UpdatedAt           time.Time     `json:"updated_at"`

	// Encrypted secret fields (never serialized to JSON responses)
	EncSecretDEK     string `json:"-"`
	EncSecretData    string `json:"-"`
	EncPassDEK       string `json:"-"`
	EncPassData      string `json:"-"`
	EncPTYSecretDEK  string `json:"-"`
	EncPTYSecretData string `json:"-"`
	EncPTYTOTPDEK    string `json:"-"`
	EncPTYTOTPData   string `json:"-"`
}

type KnownHost struct {
	HostID          int64     `json:"host_id"`
	Address         string    `json:"address"`
	Port            int       `json:"port"`
	KeyType         string    `json:"key_type"`
	Fingerprint     string    `json:"fingerprint"`
	PublicKeyBase64 string    `json:"public_key_base64"`
	TrustedAt       time.Time `json:"trusted_at"`
}

type AuditLog struct {
	ID               int64     `json:"id"`
	HostID           int64     `json:"host_id"`
	HostName         string    `json:"host_name"`
	EventType        string    `json:"event_type"` // CONNECT, DISCONNECT, BLOCKED_CMD, MITM_ALERT, TOFU_TRUST, VAULT_UNLOCK, VAULT_LOCK
	Severity         string    `json:"severity"`   // INFO, WARN, CRITICAL
	ClientIP         string    `json:"client_ip"`
	Detail           string    `json:"detail"`
	CreatedAt        time.Time `json:"created_at"`
	OperationID      string    `json:"operation_id,omitempty"`
	SessionID        string    `json:"session_id,omitempty"`
	BatchID          string    `json:"batch_id,omitempty"`
	ItemID           string    `json:"item_id,omitempty"`
	RemotePath       string    `json:"remote_path,omitempty"`
	TargetPath       string    `json:"target_path,omitempty"`
	RequestedMode    string    `json:"requested_mode,omitempty"`
	BytesTransferred int64     `json:"bytes_transferred,omitempty"`
	Result           string    `json:"result,omitempty"`
	Reason           string    `json:"reason,omitempty"`
}

type Recording struct {
	ID        string    `json:"id"`
	HostID    int64     `json:"host_id"`
	HostName  string    `json:"host_name"`
	ClientIP  string    `json:"client_ip"`
	FilePath  string    `json:"-"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at"`
	SizeBytes int64     `json:"size_bytes"`
	Format    string    `json:"format"`
	State     string    `json:"state"`
	EncDEK    string    `json:"-"`
	SourceTag string    `json:"-"`
}

type Store struct {
	db           *sql.DB
	auditReader  *sql.DB
	auditOwner   string
	auditDir     string
	auditLock    *os.File
	auditMu      sync.Mutex
	auditCond    *sync.Cond
	auditActive  map[string]bool
	auditClosing bool
	closeOnce    sync.Once
	closeErr     error
}

type sqlExecutor interface {
	Exec(query string, args ...any) (sql.Result, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type immediateTx struct {
	conn   *sql.Conn
	closed bool
}

// beginImmediateTx opens a write transaction with BEGIN IMMEDIATE so SQLite
// acquires the RESERVED write lock upfront and honors busy_timeout instead of
// failing immediately with SQLITE_BUSY on a deferred read-to-write upgrade.
func (s *Store) beginImmediateTx(ctx context.Context) (*immediateTx, error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &immediateTx{conn: conn}, nil
}

func (t *immediateTx) Exec(query string, args ...any) (sql.Result, error) {
	return t.conn.ExecContext(context.Background(), query, args...)
}

func (t *immediateTx) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return t.conn.ExecContext(ctx, query, args...)
}

func (t *immediateTx) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return t.conn.QueryContext(ctx, query, args...)
}

func (t *immediateTx) QueryRow(query string, args ...any) *sql.Row {
	return t.conn.QueryRowContext(context.Background(), query, args...)
}

func (t *immediateTx) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return t.conn.QueryRowContext(ctx, query, args...)
}

func (t *immediateTx) Commit() error {
	if t.closed {
		return sql.ErrTxDone
	}
	t.closed = true
	_, err := t.conn.ExecContext(context.Background(), "COMMIT")
	if err != nil {
		// A failed SQLite COMMIT can leave the transaction active. Roll it
		// back before the connection returns to the store's single slot.
		_, _ = t.conn.ExecContext(context.Background(), "ROLLBACK")
	}
	_ = t.conn.Close()
	return err
}

func (t *immediateTx) Rollback() error {
	if t.closed {
		return sql.ErrTxDone
	}
	t.closed = true
	_, err := t.conn.ExecContext(context.Background(), "ROLLBACK")
	_ = t.conn.Close()
	return err
}

const storeBusyTimeout = 5 * time.Second

var restoreBusyTimeout = fmt.Sprintf("PRAGMA busy_timeout=%d", storeBusyTimeout.Milliseconds())

func Open(dbPath string) (*Store, error) {
	if dbPath != ":memory:" {
		var err error
		dbPath, err = filepath.Abs(dbPath)
		if err != nil {
			return nil, fmt.Errorf("resolve database path: %w", err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}

	connectionPragmas := fmt.Sprintf("_pragma=busy_timeout(%d)&_pragma=cache_size(-256)&_pragma=mmap_size(0)&_pragma=temp_store(FILE)", storeBusyTimeout.Milliseconds())
	dsn := "file:" + dbPath + "?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&" + connectionPragmas
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Keep ordinary store operations on one connection to limit page caches
	// and mmap arenas. Audit export opens its own reader only when needed.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	// Restrict DB file permissions to owner only
	_ = os.Chmod(dbPath, 0o600)

	s := &Store{db: db, auditReader: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate db: %w", err)
	}
	if dbPath != ":memory:" {
		reader, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro&"+connectionPragmas)
		if err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("open audit reader: %w", err)
		}
		reader.SetMaxOpenConns(1)
		reader.SetMaxIdleConns(0)
		s.auditReader = reader
	}
	if err := s.startSFTPAuditOwner(filepath.Dir(dbPath)); err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("initialize audit ownership: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error {
	s.closeOnce.Do(func() {
		s.auditMu.Lock()
		s.auditClosing = true
		for len(s.auditActive) != 0 {
			s.auditCond.Wait()
		}
		s.auditMu.Unlock()
		s.closeErr = s.db.Close()
		if s.auditReader != s.db {
			s.closeErr = errors.Join(s.closeErr, s.auditReader.Close())
		}
		if s.auditLock != nil {
			if err := s.auditLock.Close(); s.closeErr == nil {
				s.closeErr = err
			}
		}
	})
	return s.closeErr
}

// ShrinkMemory asks SQLite to release unused page cache memory immediately.
func (s *Store) ShrinkMemory() error {
	if s == nil || s.db == nil {
		return nil
	}
	_, err := s.db.Exec("PRAGMA shrink_memory")
	return err
}

const legacySchema = `
CREATE TABLE IF NOT EXISTS vault_meta (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	salt_b64 TEXT NOT NULL,
	verifier_b64 TEXT NOT NULL,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS hosts (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	address TEXT NOT NULL,
	port INTEGER NOT NULL DEFAULT 22,
	username TEXT NOT NULL,
	auth_type TEXT NOT NULL,
	enc_secret_dek TEXT NOT NULL DEFAULT '',
	enc_secret_data TEXT NOT NULL DEFAULT '',
	enc_pass_dek TEXT NOT NULL DEFAULT '',
	enc_pass_data TEXT NOT NULL DEFAULT '',
	guard_enabled INTEGER NOT NULL DEFAULT 1,
	notes TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS known_hosts (
	host_id INTEGER PRIMARY KEY,
	key_type TEXT NOT NULL,
	fingerprint TEXT NOT NULL,
	public_key_b64 TEXT NOT NULL,
	trusted_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	FOREIGN KEY(host_id) REFERENCES hosts(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS audit_logs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	host_id INTEGER NOT NULL DEFAULT 0,
	host_name TEXT NOT NULL DEFAULT '',
	event_type TEXT NOT NULL,
	severity TEXT NOT NULL DEFAULT 'INFO',
	client_ip TEXT NOT NULL DEFAULT '',
	detail TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS recordings (
	id TEXT PRIMARY KEY,
	host_id INTEGER NOT NULL,
	host_name TEXT NOT NULL,
	client_ip TEXT NOT NULL DEFAULT '',
	file_path TEXT NOT NULL,
	started_at DATETIME NOT NULL,
	ended_at DATETIME,
	size_bytes INTEGER NOT NULL DEFAULT 0
);
`

// --- Vault Meta ---

const vaultMetaQuery = `SELECT salt_b64, verifier_b64 FROM vault_meta WHERE id = 1`

func (s *Store) GetVaultMeta() (*crypto.VaultMeta, error) {
	return readVaultMeta(s.db.QueryRow(vaultMetaQuery))
}

func readVaultMeta(row *sql.Row) (*crypto.VaultMeta, error) {
	var m crypto.VaultMeta
	err := row.Scan(&m.SaltBase64, &m.VerifierBase64)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *Store) SaveVaultMeta(m *crypto.VaultMeta) error {
	_, err := s.db.Exec(
		`INSERT INTO vault_meta (id, salt_b64, verifier_b64) VALUES (1, ?, ?)`,
		m.SaltBase64, m.VerifierBase64,
	)
	return err
}

// --- Hosts ---

const hostRelationsColumns = `
	COALESCE(h.group_id, 0), (SELECT json_group_array(tag_id) FROM host_tags WHERE host_id = h.id),
	COALESCE(h.ssh_key_id, 0), h.route_pending,
	(SELECT json_group_array(jump_id ORDER BY position) FROM host_jumps WHERE host_id = h.id),
	h.agent_provider, h.agent_pipe, h.keyboard_interactive, h.proxy_kind, h.proxy_address, h.keep_alive_seconds,
	h.route_mode, h.is_bastion, h.forward_agent, h.pty_jump_config, h.proxy_cmd_bin, h.proxy_cmd_args, h.highlight_scheme,
	h.recording_disabled, h.is_jumpserver
`

func (s *Store) ListHosts() ([]Host, error) {
	rows, err := s.db.Query(`
		SELECT h.id, h.name, h.address, h.port, h.username, h.auth_type,
		       h.enc_secret_data, h.enc_pass_data, h.enc_pty_secret_data, h.enc_pty_totp_data,
		       h.guard_enabled, h.notes,
		       h.created_at, h.updated_at, COALESCE(k.fingerprint, ''), ` + hostRelationsColumns + `
		FROM hosts h
		LEFT JOIN known_hosts k ON k.host_id = h.id
		ORDER BY h.id DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var hosts []Host
	for rows.Next() {
		var h Host
		var secData, passData, ptySecData, ptyTOTPData, tags, jumps, proxyArgs string
		var guardInt, bastionInt, fwdAgentInt, recordingInt int
		if err := rows.Scan(
			&h.ID, &h.Name, &h.Address, &h.Port, &h.Username, &h.AuthType,
			&secData, &passData, &ptySecData, &ptyTOTPData,
			&guardInt, &h.Notes,
			&h.CreatedAt, &h.UpdatedAt, &h.KnownHostFP, &h.GroupID, &tags, &h.SSHKeyID, &h.RoutePending, &jumps,
			&h.AgentProvider, &h.AgentPipe, &h.KeyboardInteractive, &h.ProxyKind, &h.ProxyAddress, &h.KeepAliveSeconds,
			&h.RouteMode, &bastionInt, &fwdAgentInt, &h.PTYJumpConfig, &h.ProxyCmdBin, &proxyArgs, &h.HighlightScheme,
			&recordingInt, &h.IsJumpServer,
		); err != nil {
			return nil, err
		}
		if err := h.scanRelations(tags, jumps, proxyArgs); err != nil {
			return nil, err
		}
		h.RouteMode = normalizeRouteMode(h.RouteMode)
		h.GuardEnabled = guardInt != 0
		h.RecordingDisabled = recordingInt != 0
		h.IsBastion = bastionInt != 0
		h.ForwardAgent = fwdAgentInt != 0
		h.HasSecret = secData != ""
		h.HasPassphrase = passData != ""
		h.HasPTYSecret = ptySecData != ""
		h.HasPTYTOTP = ptyTOTPData != ""
		hosts = append(hosts, h)
	}
	if hosts == nil {
		hosts = []Host{}
	}
	return hosts, rows.Err()
}

func (s *Store) GetHost(id int64) (*Host, error) {
	return s.GetHostContext(context.Background(), id)
}

func (s *Store) GetHostContext(ctx context.Context, id int64) (*Host, error) {
	return scanHost(s.db.QueryRowContext(ctx, hostFullQuery+" WHERE h.id = ?", id))
}

func readHost(db interface{ QueryRow(string, ...any) *sql.Row }, id int64) (*Host, error) {
	return scanHost(db.QueryRow(hostFullQuery+" WHERE h.id = ?", id))
}

const hostFullQuery = `
	SELECT h.id, h.name, h.address, h.port, h.username, h.auth_type,
	       h.enc_secret_dek, h.enc_secret_data, h.enc_pass_dek, h.enc_pass_data,
	       h.enc_pty_secret_dek, h.enc_pty_secret_data, h.enc_pty_totp_dek, h.enc_pty_totp_data,
	       h.guard_enabled, h.notes, h.created_at, h.updated_at, COALESCE(k.fingerprint, ''), ` + hostRelationsColumns + `
	FROM hosts h LEFT JOIN known_hosts k ON k.host_id = h.id
`

func scanHost(row interface{ Scan(...any) error }) (*Host, error) {
	var h Host
	var guardInt, bastionInt, fwdAgentInt, recordingInt int
	var tags, jumps, proxyArgs string
	err := row.Scan(
		&h.ID, &h.Name, &h.Address, &h.Port, &h.Username, &h.AuthType,
		&h.EncSecretDEK, &h.EncSecretData, &h.EncPassDEK, &h.EncPassData,
		&h.EncPTYSecretDEK, &h.EncPTYSecretData, &h.EncPTYTOTPDEK, &h.EncPTYTOTPData,
		&guardInt, &h.Notes, &h.CreatedAt, &h.UpdatedAt, &h.KnownHostFP, &h.GroupID, &tags, &h.SSHKeyID, &h.RoutePending, &jumps,
		&h.AgentProvider, &h.AgentPipe, &h.KeyboardInteractive, &h.ProxyKind, &h.ProxyAddress, &h.KeepAliveSeconds,
		&h.RouteMode, &bastionInt, &fwdAgentInt, &h.PTYJumpConfig, &h.ProxyCmdBin, &proxyArgs, &h.HighlightScheme,
		&recordingInt, &h.IsJumpServer,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := h.scanRelations(tags, jumps, proxyArgs); err != nil {
		return nil, err
	}
	h.RouteMode = normalizeRouteMode(h.RouteMode)
	h.GuardEnabled = guardInt != 0
	h.RecordingDisabled = recordingInt != 0
	h.IsBastion = bastionInt != 0
	h.ForwardAgent = fwdAgentInt != 0
	h.HasSecret = h.EncSecretData != ""
	h.HasPassphrase = h.EncPassData != ""
	h.HasPTYSecret = h.EncPTYSecretData != ""
	h.HasPTYTOTP = h.EncPTYTOTPData != ""
	return &h, nil
}

func (h *Host) scanRelations(tags, jumps, proxyArgs string) error {
	if err := json.Unmarshal([]byte(tags), &h.TagIDs); err != nil {
		return fmt.Errorf("read tags for host %d: %w", h.ID, err)
	}
	if err := json.Unmarshal([]byte(jumps), &h.JumpIDs); err != nil {
		return fmt.Errorf("read jumps for host %d: %w", h.ID, err)
	}
	if proxyArgs != "" && proxyArgs != "[]" {
		if err := json.Unmarshal([]byte(proxyArgs), &h.ProxyCmdArgs); err != nil {
			return fmt.Errorf("read proxy_cmd_args for host %d: %w", h.ID, err)
		}
	}
	return nil
}

func encodeProxyCmdArgs(args []string) (string, error) {
	if len(args) == 0 {
		return "[]", nil
	}
	b, err := json.Marshal(args)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (w *CredentialWriter) CreateHost(h *Host) (int64, error) {
	tx, err := w.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	id, err := createHost(tx, h)
	if err != nil {
		return 0, err
	}
	if err := w.commit(context.Background(), tx); err != nil {
		return 0, err
	}
	return id, nil
}

func createHost(tx *sql.Tx, h *Host) (int64, error) {
	id, err := insertHost(tx, h, 0, nil, nil)
	if err != nil {
		return 0, err
	}
	return id, saveHostRelations(tx, id, h)
}

func insertHost(tx sqlExecutor, h *Host, id int64, createdAt, updatedAt any) (int64, error) {
	proxyArgsJSON, err := encodeProxyCmdArgs(h.ProxyCmdArgs)
	if err != nil {
		return 0, err
	}
	res, err := tx.Exec(`
		INSERT INTO hosts (
			id, name, address, port, username, auth_type,
			enc_secret_dek, enc_secret_data, enc_pass_dek, enc_pass_data,
			enc_pty_secret_dek, enc_pty_secret_data, enc_pty_totp_dek, enc_pty_totp_data,
			guard_enabled, notes, group_id, ssh_key_id, route_pending, agent_provider, agent_pipe,
			keyboard_interactive, proxy_kind, proxy_address, keep_alive_seconds,
			route_mode, is_bastion, forward_agent, pty_jump_config, proxy_cmd_bin, proxy_cmd_args, highlight_scheme,
			recording_disabled, is_jumpserver,
			created_at, updated_at
		) VALUES (NULLIF(?, 0), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, 0), NULLIF(?, 0), ?, ?, ?, ?, ?, ?, ?,
			?, ?, ?, ?, ?, ?, ?,
			?, ?,
			COALESCE(?, CURRENT_TIMESTAMP), COALESCE(?, CURRENT_TIMESTAMP))
	`, id, h.Name, h.Address, h.Port, h.Username, h.AuthType,
		h.EncSecretDEK, h.EncSecretData, h.EncPassDEK, h.EncPassData,
		h.EncPTYSecretDEK, h.EncPTYSecretData, h.EncPTYTOTPDEK, h.EncPTYTOTPData,
		h.GuardEnabled, h.Notes, h.GroupID, h.SSHKeyID, h.RoutePending, h.AgentProvider, h.AgentPipe,
		h.KeyboardInteractive, h.ProxyKind, h.ProxyAddress, h.KeepAliveSeconds,
		normalizeRouteMode(h.RouteMode), h.IsBastion || h.IsJumpServer, h.ForwardAgent, h.PTYJumpConfig, h.ProxyCmdBin, proxyArgsJSON,
		termhighlight.NormalizeBindingScheme(h.HighlightScheme),
		h.RecordingDisabled, h.IsJumpServer,
		createdAt, updatedAt,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (w *CredentialWriter) UpdateHost(h *Host) error {
	proxyArgsJSON, err := encodeProxyCmdArgs(h.ProxyCmdArgs)
	if err != nil {
		return err
	}
	tx, err := w.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	previous, err := readHost(tx, h.ID)
	if err != nil {
		return err
	}
	if !previous.SameSSHRoute(*h) {
		// A background listener was authorized on a specific route. Changing
		// any hop invalidates that choice for dependent hosts as well.
		if _, err := tx.Exec(`WITH RECURSIVE affected(id) AS (
			SELECT ? UNION SELECT j.host_id FROM host_jumps j JOIN affected a ON j.jump_id = a.id
		) UPDATE forward_rules SET auto_start=0 WHERE host_id IN (SELECT id FROM affected)`, h.ID); err != nil {
			return err
		}
	}
	result, err := tx.Exec(`
		UPDATE hosts
		SET name = ?, address = ?, port = ?, username = ?, auth_type = ?,
		    enc_secret_dek = ?, enc_secret_data = ?, enc_pass_dek = ?, enc_pass_data = ?,
		    enc_pty_secret_dek = ?, enc_pty_secret_data = ?, enc_pty_totp_dek = ?, enc_pty_totp_data = ?,
		    guard_enabled = ?, notes = ?, group_id = NULLIF(?, 0), ssh_key_id = NULLIF(?, 0),
		    route_pending = ?, agent_provider = ?, agent_pipe = ?, keyboard_interactive = ?,
		    proxy_kind = ?, proxy_address = ?, keep_alive_seconds = ?,
		    route_mode = ?, is_bastion = ?, forward_agent = ?, pty_jump_config = ?,
		    proxy_cmd_bin = ?, proxy_cmd_args = ?, highlight_scheme = ?, recording_disabled = ?, is_jumpserver = ?,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, h.Name, h.Address, h.Port, h.Username, h.AuthType,
		h.EncSecretDEK, h.EncSecretData, h.EncPassDEK, h.EncPassData,
		h.EncPTYSecretDEK, h.EncPTYSecretData, h.EncPTYTOTPDEK, h.EncPTYTOTPData,
		h.GuardEnabled, h.Notes, h.GroupID, h.SSHKeyID, h.RoutePending, h.AgentProvider, h.AgentPipe,
		h.KeyboardInteractive, h.ProxyKind, h.ProxyAddress, h.KeepAliveSeconds,
		normalizeRouteMode(h.RouteMode), h.IsBastion || h.IsJumpServer, h.ForwardAgent, h.PTYJumpConfig,
		h.ProxyCmdBin, proxyArgsJSON, termhighlight.NormalizeBindingScheme(h.HighlightScheme), h.RecordingDisabled, h.IsJumpServer, h.ID,
	)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec("DELETE FROM host_tags WHERE host_id = ?", h.ID); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM host_jumps WHERE host_id = ?", h.ID); err != nil {
		return err
	}
	if err := saveHostRelations(tx, h.ID, h); err != nil {
		return err
	}
	return w.commit(context.Background(), tx)
}

func (s *Store) DeleteHost(id int64) error {
	_, err := s.db.Exec(`DELETE FROM hosts WHERE id = ?`, id)
	return err
}

// --- Known Hosts (Anti-MITM TOFU) ---

func (s *Store) GetKnownHost(hostID int64) (*KnownHost, error) {
	return s.GetKnownHostContext(context.Background(), hostID)
}

func (s *Store) GetKnownHostContext(ctx context.Context, hostID int64) (*KnownHost, error) {
	var kh KnownHost
	err := s.db.QueryRowContext(ctx, `
		SELECT host_id, address, port, key_type, fingerprint, public_key_b64, trusted_at
		FROM known_hosts WHERE host_id = ?
	`, hostID).Scan(&kh.HostID, &kh.Address, &kh.Port, &kh.KeyType, &kh.Fingerprint, &kh.PublicKeyBase64, &kh.TrustedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &kh, nil
}

func (s *Store) UpsertKnownHost(kh *KnownHost) error {
	result, err := s.db.Exec(`
		INSERT INTO known_hosts (host_id, address, port, key_type, fingerprint, public_key_b64, trusted_at)
		SELECT id, address, port, ?, ?, ?, CURRENT_TIMESTAMP
		FROM hosts
		WHERE id = ? AND ((address = ? AND port = ?) OR (? = '' AND ? = 0))
		ON CONFLICT(host_id) DO UPDATE SET
			address = excluded.address,
			port = excluded.port,
			key_type = excluded.key_type,
			fingerprint = excluded.fingerprint,
			public_key_b64 = excluded.public_key_b64,
			trusted_at = CURRENT_TIMESTAMP
	`, kh.KeyType, kh.Fingerprint, kh.PublicKeyBase64, kh.HostID, kh.Address, kh.Port, kh.Address, kh.Port)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) DeleteKnownHost(hostID int64) error {
	_, err := s.db.Exec(`DELETE FROM known_hosts WHERE host_id = ?`, hostID)
	return err
}

// --- Audit Logs ---

func (s *Store) AddAuditLog(hostID int64, hostName, eventType, severity, clientIP, detail string) {
	_ = s.AddAuditLogContext(context.Background(), hostID, hostName, eventType, severity, clientIP, detail)
}

func (s *Store) AddAuditLogContext(ctx context.Context, hostID int64, hostName, eventType, severity, clientIP, detail string) error {
	_, err := s.execAudit(ctx, `
		INSERT INTO audit_logs (host_id, host_name, event_type, severity, client_ip, detail)
		VALUES (?, ?, ?, ?, ?, ?)
	`, hostID, hostName, eventType, severity, clientIP, detail)
	return err
}

func (s *Store) ListAuditLogs(limit int) ([]AuditLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(`
		SELECT id, host_id, host_name, event_type, severity, client_ip, detail, created_at, COALESCE(operation_id,''), session_id, batch_id, item_id, remote_path, target_path, requested_mode, bytes_transferred, result, reason
		FROM audit_logs ORDER BY id DESC LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var logs []AuditLog
	for rows.Next() {
		var l AuditLog
		if err := rows.Scan(&l.ID, &l.HostID, &l.HostName, &l.EventType, &l.Severity, &l.ClientIP, &l.Detail, &l.CreatedAt, &l.OperationID, &l.SessionID, &l.BatchID, &l.ItemID, &l.RemotePath, &l.TargetPath, &l.RequestedMode, &l.BytesTransferred, &l.Result, &l.Reason); err != nil {
			return nil, err
		}
		logs = append(logs, l)
	}
	if logs == nil {
		logs = []AuditLog{}
	}
	return logs, rows.Err()
}

// --- Recordings ---

func (s *Store) CreateRecording(r *Recording) error {
	_, err := s.db.Exec(`
		INSERT INTO recordings (id, host_id, host_name, client_ip, file_path, started_at, ended_at, size_bytes, retention_ended_ns)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, r.ID, r.HostID, r.HostName, r.ClientIP, r.FilePath, r.StartedAt, r.StartedAt, 0, r.StartedAt.UnixNano())
	return err
}

func (s *Store) FinishRecording(id string, endedAt time.Time, sizeBytes int64) error {
	_, err := s.db.Exec(`
		UPDATE recordings SET ended_at = ?, size_bytes = ?, retention_ended_ns = ? WHERE id = ?
	`, endedAt, sizeBytes, endedAt.UnixNano(), id)
	return err
}

func (s *Store) ListRecordings(limit int) ([]Recording, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.Query(`
		SELECT id, host_id, host_name, client_ip, file_path, started_at, ended_at, size_bytes, format, state, enc_dek, source_tag
		FROM recordings ORDER BY started_at DESC LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var recs []Recording
	for rows.Next() {
		var r Recording
		if err := rows.Scan(&r.ID, &r.HostID, &r.HostName, &r.ClientIP, &r.FilePath, &r.StartedAt, &r.EndedAt, &r.SizeBytes, &r.Format, &r.State, &r.EncDEK, &r.SourceTag); err != nil {
			return nil, err
		}
		recs = append(recs, r)
	}
	if recs == nil {
		recs = []Recording{}
	}
	return recs, rows.Err()
}

func (s *Store) GetRecording(id string) (*Recording, error) {
	var r Recording
	err := s.db.QueryRow(`
		SELECT id, host_id, host_name, client_ip, file_path, started_at, ended_at, size_bytes, format, state, enc_dek, source_tag
		FROM recordings WHERE id = ?
	`, id).Scan(&r.ID, &r.HostID, &r.HostName, &r.ClientIP, &r.FilePath, &r.StartedAt, &r.EndedAt, &r.SizeBytes, &r.Format, &r.State, &r.EncDEK, &r.SourceTag)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}
