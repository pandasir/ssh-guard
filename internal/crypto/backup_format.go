package crypto

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	backupMagic       = "SSH-GUARD-BACKUP\x01"
	backupHeaderBytes = len(backupMagic) + saltSize
	backupFrameLimit  = 4 << 20
	backupSizeLimit   = 512 << 20
)

var ErrInvalidBackup = errors.New("备份密码错误、文件损坏或格式不受支持")

type BackupCipher struct {
	header   []byte
	frames   cipher.AEAD
	Wrap     *Vault
	canWrite bool
}

func NewBackupCipher(password string) (*BackupCipher, error) {
	return NewBackupCipherVersion(password, 1)
}

func (b *BackupCipher) Version() byte { return b.header[len(backupMagic)-1] }

func supportedBackupVersion(version byte) bool { return version >= 1 && version <= 4 }

func NewBackupCipherVersion(password string, version byte) (*BackupCipher, error) {
	if !supportedBackupVersion(version) {
		return nil, ErrInvalidBackup
	}
	if len(password) < 8 {
		return nil, errors.New("备份密码至少需要 8 个字符")
	}
	header := make([]byte, backupHeaderBytes)
	copy(header, backupMagic)
	header[len(backupMagic)-1] = version
	if _, err := rand.Read(header[len(backupMagic):]); err != nil {
		return nil, err
	}
	backup, err := deriveBackupCipher(password, header)
	if err == nil {
		backup.canWrite = true
	}
	return backup, err
}

func ReadBackupCipher(r io.Reader, password string) (*BackupCipher, error) {
	header := make([]byte, backupHeaderBytes)
	if _, err := io.ReadFull(r, header); err != nil || string(header[:len(backupMagic)-1]) != backupMagic[:len(backupMagic)-1] || !supportedBackupVersion(header[len(backupMagic)-1]) {
		return nil, ErrInvalidBackup
	}
	return deriveBackupCipher(password, header)
}

func deriveBackupCipher(password string, header []byte) (*BackupCipher, error) {
	// The v1 backup parameters are fixed independently of local vault defaults.
	root := deriveArgon2id(password, header[len(backupMagic):], 3, 64*1024, 4, 32)
	defer Zeroize(root)
	frameKey, err := hkdf.Key(sha256.New, root, nil, fmt.Sprintf("SSH-Guard backup v%d frame", header[len(backupMagic)-1]), 32)
	if err != nil {
		return nil, err
	}
	defer Zeroize(frameKey)
	block, err := aes.NewCipher(frameKey)
	if err != nil {
		return nil, err
	}
	frames, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	wrapKey, err := hkdf.Key(sha256.New, root, nil, fmt.Sprintf("SSH-Guard backup v%d DEK", header[len(backupMagic)-1]), 32)
	if err != nil {
		return nil, err
	}
	return &BackupCipher{header: header, frames: frames, Wrap: &Vault{kek: wrapKey}}, nil
}

func (b *BackupCipher) Close() {
	b.Wrap.Lock()
	b.frames = nil
}

type BackupWriter struct {
	cipher *BackupCipher
	out    io.Writer
	next   uint64
	bytes  int64
	closed bool
}

func (b *BackupCipher) Writer(w io.Writer) (*BackupWriter, error) {
	if !b.canWrite {
		return nil, errors.New("备份只能写入一次")
	}
	b.canWrite = false
	if err := writeBackupBytes(w, b.header); err != nil {
		return nil, err
	}
	return &BackupWriter{cipher: b, out: w, bytes: int64(backupHeaderBytes)}, nil
}

func (w *BackupWriter) Record(data []byte) error {
	if len(data) == 0 || len(data) > backupFrameLimit || w.closed {
		return errors.New("备份记录大小或状态无效")
	}
	return w.frame(data)
}

func (w *BackupWriter) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	return w.frame(nil)
}

func (w *BackupWriter) frame(data []byte) error {
	size := uint32(len(data) + w.cipher.frames.Overhead())
	w.bytes += int64(size) + 4
	if w.bytes > backupSizeLimit {
		return errors.New("备份超出格式大小上限")
	}
	var prefix [4]byte
	binary.BigEndian.PutUint32(prefix[:], size)
	nonce, aad := w.cipher.frameParameters(w.next, prefix)
	w.next++
	encrypted := w.cipher.frames.Seal(nil, nonce, data, aad)
	if err := writeBackupBytes(w.out, prefix[:]); err != nil {
		return err
	}
	return writeBackupBytes(w.out, encrypted)
}

func writeBackupBytes(w io.Writer, data []byte) error {
	if n, err := w.Write(data); err != nil {
		return err
	} else if n != len(data) {
		return io.ErrShortWrite
	}
	return nil
}

type BackupReader struct {
	cipher *BackupCipher
	in     io.Reader
	next   uint64
	bytes  int64
	closed bool
}

func (b *BackupCipher) Reader(r io.Reader) *BackupReader {
	return &BackupReader{cipher: b, in: r, bytes: int64(backupHeaderBytes)}
}

func (b *BackupCipher) Verify(r io.Reader) error {
	header := make([]byte, backupHeaderBytes)
	if _, err := io.ReadFull(r, header); err != nil || !bytes.Equal(header, b.header) {
		return ErrInvalidBackup
	}
	reader := b.Reader(r)
	for {
		record, err := reader.Record()
		Zeroize(record)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// Record returns EOF only after an authenticated footer and no trailing data.
func (r *BackupReader) Record() ([]byte, error) {
	if r.closed {
		return nil, io.EOF
	}
	var prefix [4]byte
	if _, err := io.ReadFull(r.in, prefix[:]); err != nil {
		return nil, ErrInvalidBackup
	}
	size := int(binary.BigEndian.Uint32(prefix[:]))
	if size < r.cipher.frames.Overhead() || size > backupFrameLimit+r.cipher.frames.Overhead() {
		return nil, ErrInvalidBackup
	}
	r.bytes += int64(size) + 4
	if r.bytes > backupSizeLimit {
		return nil, ErrInvalidBackup
	}
	sealed := make([]byte, size)
	if _, err := io.ReadFull(r.in, sealed); err != nil {
		return nil, ErrInvalidBackup
	}
	nonce, aad := r.cipher.frameParameters(r.next, prefix)
	r.next++
	plain, err := r.cipher.frames.Open(sealed[:0], nonce, sealed, aad)
	if err != nil {
		return nil, ErrInvalidBackup
	}
	if len(plain) != 0 {
		return plain, nil
	}
	if n, err := io.ReadFull(r.in, prefix[:1]); n != 0 || err != io.EOF {
		return nil, fmt.Errorf("%w：备份尾部含额外数据", ErrInvalidBackup)
	}
	r.closed = true
	return nil, io.EOF
}

func (b *BackupCipher) frameParameters(seq uint64, prefix [4]byte) ([]byte, []byte) {
	var nonce [12]byte
	binary.BigEndian.PutUint64(nonce[4:], seq)
	aad := make([]byte, 0, len(b.header)+len(nonce)+len(prefix))
	aad = append(aad, b.header...)
	aad = append(aad, nonce[:]...)
	aad = append(aad, prefix[:]...)
	return nonce[:], aad
}
