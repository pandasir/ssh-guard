package crypto

import (
	"crypto/subtle"
	"encoding/base64"
)

// HasSameKey verifies that an independent password check belongs to this vault.
func (v *Vault) HasSameKey(other *Vault) bool {
	key, err := other.copyKey()
	if err != nil {
		return false
	}
	defer Zeroize(key)
	v.mu.RLock()
	defer v.mu.RUnlock()
	return subtle.ConstantTimeCompare(v.kek, key) == 1
}

// Revision identifies the current unlock so a pending operation cannot commit
// after a lock followed by another unlock.
func (v *Vault) Revision() (uint64, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if len(v.kek) != int(argonKeyLen) {
		return 0, ErrVaultLocked
	}
	return v.revision, nil
}

// MetadataAt returns the persisted key identity of the specified unlock.
func (v *Vault) MetadataAt(revision uint64) (VaultMeta, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if v.revision != revision || len(v.kek) != int(argonKeyLen) {
		return VaultMeta{}, ErrVaultLocked
	}
	return v.meta, nil
}

// CommitAt orders a final publication or SQLite commit against Lock.
// commit must not call back into this Vault.
func (v *Vault) CommitAt(revision uint64, lockAfter bool, commit func() error) error {
	if lockAfter {
		v.mu.Lock()
		defer v.mu.Unlock()
	} else {
		v.mu.RLock()
		defer v.mu.RUnlock()
	}
	if v.revision != revision || len(v.kek) != int(argonKeyLen) {
		return ErrVaultLocked
	}
	if err := commit(); err != nil {
		return err
	}
	if lockAfter {
		v.lock()
	}
	return nil
}

// Rewrap moves an envelope's DEK between vault keys without opening its
// credential payload.
func (v *Vault) Rewrap(env Envelope, destination *Vault) (Envelope, error) {
	if env.EncDEK == "" && env.EncSecret == "" {
		return env, nil
	}
	sourceKey, err := v.copyKey()
	if err != nil {
		return Envelope{}, err
	}
	defer Zeroize(sourceKey)
	destKey, err := destination.copyKey()
	if err != nil {
		return Envelope{}, err
	}
	defer Zeroize(destKey)
	data, err := base64.StdEncoding.DecodeString(env.EncSecret)
	if err != nil || len(data) < 12+16 {
		return Envelope{}, ErrCorruptedCipher
	}
	wrapped, err := base64.StdEncoding.DecodeString(env.EncDEK)
	if err != nil {
		return Envelope{}, ErrCorruptedCipher
	}
	dek, err := aesGCMDecrypt(sourceKey, wrapped)
	if err != nil || len(dek) != dekSize {
		Zeroize(dek)
		return Envelope{}, ErrCorruptedCipher
	}
	defer Zeroize(dek)
	newDEK, err := aesGCMEncrypt(destKey, dek)
	if err != nil {
		return Envelope{}, err
	}
	env.EncDEK = base64.StdEncoding.EncodeToString(newDEK)
	return env, nil
}

func (v *Vault) copyKey() ([]byte, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if len(v.kek) != int(argonKeyLen) {
		return nil, ErrVaultLocked
	}
	return append([]byte(nil), v.kek...), nil
}
