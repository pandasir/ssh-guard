package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"

	"ssh-guard/internal/crypto"
)

const (
	MaxHostMemoryBytes = 256 << 10
	// Version, enabled flag, row ID, revision and a digest of the pinned identity.
	memoryHeaderBytes      = 2 + 8 + 8 + sha256.Size
	MaxHostMemoryDataBytes = MaxHostMemoryBytes - memoryHeaderBytes
)

var (
	ErrHostMemoryChanged   = errors.New("主机记忆已变化，请重新查看")
	ErrHostMemoryUntrusted = errors.New("无法确认原主机身份与可信公钥")
	ErrHostMemoryTooLarge  = errors.New("主机记忆超过 256 KiB，请精简后保存")
	ErrHostMemoryInvalid   = errors.New("主机记忆数据无效")
)

// HostMemory is an optimistic snapshot. Data belongs to the caller and can
// be cleared immediately after decoding. No plaintext is needed to recheck,
// disable or clear the same revision.
type HostMemory struct {
	HostID, ID, Revision                          int64           `json:"-"`
	Enabled                                       bool            `json:"-"`
	Data                                          json.RawMessage `json:"-"`
	ExpectedAIRevision, ExpectedInventoryRevision *int64          `json:"-"`
	source                                        memorySource
	damaged                                       bool
}

type memorySource struct {
	vault      *crypto.Vault
	unlock     uint64
	generation int64
	identity   [sha256.Size]byte
	// Keep only the small wrapped key to distinguish revisions even if the
	// caller changes the exported fields or a row is moved between hosts.
	wrapped string
	enabled bool
}

func (s *Store) HasHostMemory(ctx context.Context, hostID int64) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ai_host_memory WHERE host_id=?)`, hostID).Scan(&exists)
	return exists, err
}

// The pin is a verified key, not a host display name or a string supplied by
// a remote terminal. Include the generation so re-trusting the same key can
// never revive a prior enable or previously cleared ciphertext.
func memoryIdentity(h Host, generation int64) [sha256.Size]byte {
	return sha256.Sum256(fmt.Appendf(nil, "%d/%q/%d/%q/%q/%d", h.ID, h.Address, h.Port, h.Username, h.KnownHostFP, generation))
}

// Limit the material copied from SQLite even if a damaged database contains
// an oversized blob. Retain ID and revision for an explicit, conditional clear.
func memoryRow(ctx context.Context, tx sqlExecutor, v *crypto.Vault, unlock uint64, hostID int64) (HostMemory, crypto.Envelope, error) {
	m := HostMemory{HostID: hostID, source: memorySource{vault: v, unlock: unlock}}
	var h Host
	h.ID = hostID
	var pin KnownHost
	var env crypto.Envelope
	err := tx.QueryRowContext(ctx, `SELECT h.address,h.port,h.username,h.memory_generation,k.fingerprint,k.key_type,k.public_key_b64,k.trusted_at,
		COALESCE(m.id,0),COALESCE(m.revision,0),
		CASE WHEN length(CAST(m.enc_memory_dek AS BLOB))<=? THEN m.enc_memory_dek ELSE '' END,
		CASE WHEN length(CAST(m.enc_memory_data AS BLOB))<=? THEN m.enc_memory_data ELSE '' END
		FROM hosts h JOIN known_hosts k ON k.host_id=h.id AND k.address=h.address AND k.port=h.port
		LEFT JOIN ai_host_memory m ON m.host_id=h.id WHERE h.id=?`,
		base64.StdEncoding.EncodedLen(32+12+16), base64.StdEncoding.EncodedLen(MaxHostMemoryBytes+12+16), hostID).
		Scan(&h.Address, &h.Port, &h.Username, &m.source.generation, &pin.Fingerprint, &pin.KeyType, &pin.PublicKeyBase64, &pin.TrustedAt,
			&m.ID, &m.Revision, &env.EncDEK, &env.EncSecret)
	if errors.Is(err, sql.ErrNoRows) {
		return HostMemory{}, crypto.Envelope{}, ErrHostMemoryUntrusted
	}
	if err != nil {
		return HostMemory{}, crypto.Envelope{}, err
	}
	if checkPinnedKey(pin) != nil {
		return HostMemory{}, crypto.Envelope{}, ErrHostMemoryUntrusted
	}
	h.KnownHostFP = pin.Fingerprint
	m.source.identity = memoryIdentity(h, m.source.generation)
	m.source.wrapped = env.EncDEK
	return m, env, nil
}

func validMemoryData(data []byte) bool {
	return jsontext.Value(data).Kind() == '{' && jsontext.Value(data).IsValid()
}

func (m *HostMemory) open(env crypto.Envelope) error {
	plain, err := m.source.vault.DecryptSecret(&env)
	if err != nil {
		return err
	}
	if len(plain) <= memoryHeaderBytes || len(plain) > MaxHostMemoryBytes || plain[0] != 1 || plain[1] > 1 ||
		binary.BigEndian.Uint64(plain[2:10]) != uint64(m.ID) || binary.BigEndian.Uint64(plain[10:18]) != uint64(m.Revision) ||
		!bytes.Equal(plain[18:memoryHeaderBytes], m.source.identity[:]) || !validMemoryData(plain[memoryHeaderBytes:]) {
		crypto.Zeroize(plain)
		return crypto.ErrCorruptedCipher
	}
	m.Enabled = plain[1] == 1
	m.source.enabled = m.Enabled
	m.Data = plain[memoryHeaderBytes:len(plain):len(plain)]
	crypto.Zeroize(plain[:memoryHeaderBytes])
	return nil
}

func (m HostMemory) encrypt(data json.RawMessage) (*crypto.Envelope, error) {
	if len(data) > MaxHostMemoryDataBytes {
		return nil, ErrHostMemoryTooLarge
	}
	if !validMemoryData(data) {
		return nil, ErrHostMemoryInvalid
	}
	plain := make([]byte, memoryHeaderBytes+len(data))
	defer crypto.Zeroize(plain)
	plain[0] = 1
	if m.Enabled {
		plain[1] = 1
	}
	binary.BigEndian.PutUint64(plain[2:10], uint64(m.ID))
	binary.BigEndian.PutUint64(plain[10:18], uint64(m.Revision))
	copy(plain[18:memoryHeaderBytes], m.source.identity[:])
	copy(plain[memoryHeaderBytes:], data)
	return m.source.vault.EncryptSecret(plain)
}

// ReadHostMemory returns an empty, identity-bound snapshot for first enable.
// A corrupt row returns only a token usable by ClearHostMemory.
func (s *Store) ReadHostMemory(ctx context.Context, v *crypto.Vault, host Host) (HostMemory, error) {
	unlock, err := v.Revision()
	if err != nil {
		return HostMemory{}, err
	}
	if host.ID <= 0 || host.KnownHostFP == "" {
		return HostMemory{}, ErrHostMemoryUntrusted
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return HostMemory{}, err
	}
	defer tx.Rollback()
	if err := checkVaultWrite(ctx, tx, v, unlock); err != nil {
		return HostMemory{}, err
	}
	m, env, err := memoryRow(ctx, tx, v, unlock, host.ID)
	if err != nil {
		return HostMemory{}, err
	}
	if m.source.identity != memoryIdentity(host, m.source.generation) {
		return HostMemory{}, ErrHostMemoryUntrusted
	}
	if m.ID != 0 {
		err = m.open(env)
		if err != nil && !errors.Is(err, crypto.ErrCorruptedCipher) {
			return HostMemory{}, err
		}
		m.damaged = err != nil
	}
	if check := v.CommitAt(unlock, false, ctx.Err); check != nil {
		crypto.Zeroize(m.Data)
		return HostMemory{}, check
	}
	return m, err
}

// CheckHostMemory is the per-dispatch gate. Identity changes delete the row
// transactionally. Only metadata and the wrapped-key identity are queried.
func (s *Store) CheckHostMemory(ctx context.Context, v *crypto.Vault, prior HostMemory) error {
	if prior.source.vault != v || prior.ID <= 0 || !prior.Enabled || !prior.source.enabled || prior.damaged {
		return ErrHostMemoryChanged
	}
	var stored crypto.VaultMeta
	var valid bool
	err := s.db.QueryRowContext(ctx, `SELECT v.salt_b64,v.verifier_b64,EXISTS(
		SELECT 1 FROM ai_host_memory m JOIN hosts h ON m.host_id=h.id
		WHERE m.id=? AND m.host_id=? AND m.revision=? AND h.memory_generation=? AND m.enc_memory_dek=?)
		FROM vault_meta v WHERE v.id=1`, prior.ID, prior.HostID, prior.Revision, prior.source.generation, prior.source.wrapped).
		Scan(&stored.SaltBase64, &stored.VerifierBase64, &valid)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrVaultChanged
	}
	if err != nil {
		return err
	}
	active, err := v.MetadataAt(prior.source.unlock)
	if err != nil {
		return err
	}
	if stored != active {
		return ErrVaultChanged
	}
	if !valid {
		return ErrHostMemoryChanged
	}
	return ctx.Err()
}

func (m HostMemory) checkExpectedVersions(ctx context.Context, tx *immediateTx) error {
	if m.ExpectedAIRevision == nil && m.ExpectedInventoryRevision == nil {
		return nil
	}
	var ai, inventory int64
	if err := tx.QueryRowContext(ctx, `SELECT a.revision,i.revision FROM ai_settings a JOIN inventory_revision i ON a.id=i.id WHERE a.id=1`).Scan(&ai, &inventory); err != nil {
		return err
	}
	if m.ExpectedAIRevision != nil && *m.ExpectedAIRevision != ai || m.ExpectedInventoryRevision != nil && *m.ExpectedInventoryRevision != inventory {
		return ErrHostMemoryChanged
	}
	return nil
}

// Check the actual row after obtaining the writer lock. A stale edit or
// delete must never fall back to an insert against a different generation.
func (m HostMemory) current(ctx context.Context, tx *immediateTx, v *crypto.Vault) (crypto.Envelope, error) {
	if m.source.vault != v || m.HostID <= 0 || m.Enabled != m.source.enabled {
		return crypto.Envelope{}, ErrHostMemoryChanged
	}
	if err := checkVaultWrite(ctx, tx, v, m.source.unlock); err != nil {
		return crypto.Envelope{}, err
	}
	current, env, err := memoryRow(ctx, tx, v, m.source.unlock, m.HostID)
	if err != nil {
		return crypto.Envelope{}, err
	}
	if current.ID != m.ID || current.Revision != m.Revision || current.source.identity != m.source.identity || current.source.wrapped != m.source.wrapped {
		return crypto.Envelope{}, ErrHostMemoryChanged
	}
	return env, nil
}

// WriteHostMemory enables a new document only on explicit request. Nil data
// changes the enabled flag while preserving the stored document verbatim.
func (s *Store) WriteHostMemory(ctx context.Context, v *crypto.Vault, prior HostMemory, enabled bool, data json.RawMessage) (HostMemory, error) {
	if prior.damaged {
		return HostMemory{}, crypto.ErrCorruptedCipher
	}
	if prior.ID == 0 && !enabled {
		return HostMemory{}, ErrHostMemoryChanged
	}
	tx, err := s.beginImmediateTx(ctx)
	if err != nil {
		return HostMemory{}, err
	}
	defer tx.Rollback()
	env, err := prior.current(ctx, tx, v)
	if err != nil {
		return HostMemory{}, err
	}
	if enabled {
		if err := prior.checkExpectedVersions(ctx, tx); err != nil {
			return HostMemory{}, err
		}
	}
	next := HostMemory{HostID: prior.HostID, ID: prior.ID, Revision: prior.Revision + 1, Enabled: enabled, source: prior.source}
	next.source.enabled = enabled
	if prior.ID == 0 {
		// Read the next AUTOINCREMENT value under BEGIN IMMEDIATE, so the
		// actual ID can be sealed without writing a placeholder envelope.
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name='ai_host_memory'),0)+1`).Scan(&next.ID); err != nil {
			return HostMemory{}, err
		}
		if data == nil {
			data = json.RawMessage("{}")
		}
	} else {
		if err := prior.open(env); err != nil {
			return HostMemory{}, err
		}
		defer crypto.Zeroize(prior.Data)
		if data == nil {
			data = prior.Data
		}
	}
	encrypted, err := next.encrypt(data)
	if err != nil {
		return HostMemory{}, err
	}
	var result sql.Result
	if prior.ID == 0 {
		result, err = tx.ExecContext(ctx, `INSERT INTO ai_host_memory(id,host_id,revision,enc_memory_dek,enc_memory_data) VALUES(?,?,?,?,?)`,
			next.ID, next.HostID, next.Revision, encrypted.EncDEK, encrypted.EncSecret)
	} else {
		result, err = tx.ExecContext(ctx, `UPDATE ai_host_memory SET revision=?,enc_memory_dek=?,enc_memory_data=? WHERE id=? AND host_id=? AND revision=?`,
			next.Revision, encrypted.EncDEK, encrypted.EncSecret, prior.ID, prior.HostID, prior.Revision)
	}
	if err := requireMemoryWrite(result, err); err != nil {
		return HostMemory{}, err
	}
	next.source.wrapped = encrypted.EncDEK
	next.Data = bytes.Clone(data)
	if err := commitVaultWrite(ctx, tx, v, prior.source.unlock); err != nil {
		crypto.Zeroize(next.Data)
		return HostMemory{}, err
	}
	return next, nil
}

func requireMemoryWrite(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed != 1 {
		return ErrHostMemoryChanged
	}
	return nil
}

func (s *Store) ClearHostMemory(ctx context.Context, v *crypto.Vault, prior HostMemory) error {
	tx, err := s.beginImmediateTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := prior.current(ctx, tx, v); err != nil {
		return err
	}
	if prior.ID != 0 {
		if err := requireMemoryWrite(tx.ExecContext(ctx, `DELETE FROM ai_host_memory WHERE host_id=? AND id=? AND revision=?`, prior.HostID, prior.ID, prior.Revision)); err != nil {
			return err
		}
	}
	if err := requireMemoryWrite(tx.ExecContext(ctx, `UPDATE hosts SET memory_generation=memory_generation+1 WHERE id=? AND memory_generation=?`, prior.HostID, prior.source.generation)); err != nil {
		return err
	}
	return commitVaultWrite(ctx, tx, v, prior.source.unlock)
}
