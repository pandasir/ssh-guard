package crypto

import "crypto/subtle"

// SealQuickUnlock wraps the authenticated vault key with an independent,
// system-protected AES-256 key and binds it to the local unlock record.
func (v *Vault) SealQuickUnlock(key []byte, binding [32]byte) ([]byte, error) {
	if len(key) != dekSize {
		return nil, ErrCorruptedCipher
	}
	kek, err := v.copyKey()
	if err != nil {
		return nil, err
	}
	payload := append(kek, binding[:]...)
	defer Zeroize(kek)
	defer Zeroize(payload)
	return aesGCMEncrypt(key, payload)
}

func (v *Vault) UnlockQuick(key, sealed []byte, binding [32]byte, meta *VaultMeta) error {
	if len(key) != dekSize || len(sealed) != int(argonKeyLen)+len(binding)+12+16 {
		return ErrCorruptedCipher
	}
	payload, err := aesGCMDecrypt(key, sealed)
	if err != nil {
		return ErrCorruptedCipher
	}
	defer Zeroize(payload)
	if subtle.ConstantTimeCompare(payload[argonKeyLen:], binding[:]) != 1 {
		return ErrCorruptedCipher
	}
	return v.unlockWithKey(payload[:argonKeyLen], meta)
}
