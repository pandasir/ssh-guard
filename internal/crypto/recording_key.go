package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
)

// WrapRecordingKey binds a recording data key to its persistent recording ID.
func (v *Vault) WrapRecordingKey(id string, dek []byte) (string, error) {
	if id == "" || len(dek) != dekSize {
		return "", errors.New("invalid recording key or ID")
	}
	key, err := v.copyKey()
	if err != nil {
		return "", err
	}
	defer Zeroize(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	aad := []byte("ssh-guard recording key v1\x00" + id)
	return base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, dek, aad)), nil
}

// UnwrapRecordingKey returns a key that the caller must zeroize.
func (v *Vault) UnwrapRecordingKey(id, wrapped string) ([]byte, error) {
	if id == "" {
		return nil, ErrCorruptedCipher
	}
	key, err := v.copyKey()
	if err != nil {
		return nil, err
	}
	defer Zeroize(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	data, err := base64.StdEncoding.DecodeString(wrapped)
	if err != nil || len(data) < gcm.NonceSize()+gcm.Overhead() {
		return nil, ErrCorruptedCipher
	}
	dek, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], []byte("ssh-guard recording key v1\x00"+id))
	if err != nil || len(dek) != dekSize {
		Zeroize(dek)
		return nil, ErrCorruptedCipher
	}
	return dek, nil
}
