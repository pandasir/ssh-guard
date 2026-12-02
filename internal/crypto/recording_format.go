package crypto

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
)

const recordingMagic = "SGCAST01"
const recordingFrameLimit = 16 << 10

var ErrInvalidRecording = errors.New("录像损坏、截断或格式不受支持")

type RecordingWriter struct {
	out    io.Writer
	aead   cipher.AEAD
	id     string
	header [len(recordingMagic) + 4]byte
	seq    uint64
	closed bool
	err    error
}

func NewRecordingWriter(out io.Writer, id string, key []byte) (*RecordingWriter, error) {
	if out == nil || id == "" || len(key) != 32 {
		return nil, ErrInvalidRecording
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	var header [len(recordingMagic) + 4]byte
	copy(header[:], recordingMagic)
	if _, err := io.ReadFull(rand.Reader, header[len(recordingMagic):]); err != nil {
		return nil, err
	}
	if err := writeBackupBytes(out, header[:]); err != nil {
		return nil, err
	}
	return &RecordingWriter{out: out, aead: aead, id: id, header: header}, nil
}

func recordingFrameParameters(id string, header [len(recordingMagic) + 4]byte, seq uint64, size uint32) ([]byte, []byte) {
	var nonce [12]byte
	copy(nonce[:4], header[len(recordingMagic):])
	binary.BigEndian.PutUint64(nonce[4:], seq)
	aad := make([]byte, 0, len(recordingMagic)+len(id)+16)
	aad = append(aad, header[:]...)
	var idLength [4]byte
	binary.BigEndian.PutUint32(idLength[:], uint32(len(id)))
	aad = append(aad, idLength[:]...)
	aad = append(aad, id...)
	aad = append(aad, nonce[:]...)
	var prefix [4]byte
	binary.BigEndian.PutUint32(prefix[:], size)
	aad = append(aad, prefix[:]...)
	return nonce[:], aad
}

func (w *RecordingWriter) frame(data []byte) error {
	if w.seq == ^uint64(0) {
		return ErrInvalidRecording
	}
	var prefix [4]byte
	binary.BigEndian.PutUint32(prefix[:], uint32(len(data)+w.aead.Overhead()))
	nonce, aad := recordingFrameParameters(w.id, w.header, w.seq, binary.BigEndian.Uint32(prefix[:]))
	w.seq++
	sealed := w.aead.Seal(nil, nonce, data, aad)
	if err := writeBackupBytes(w.out, prefix[:]); err != nil {
		return err
	}
	return writeBackupBytes(w.out, sealed)
}

func (w *RecordingWriter) Write(p []byte) (int, error) {
	if w.closed {
		return 0, io.ErrClosedPipe
	}
	if w.err != nil {
		return 0, w.err
	}
	written := 0
	for len(p) > 0 {
		n := min(len(p), recordingFrameLimit)
		if err := w.frame(p[:n]); err != nil {
			w.err = err
			return written, err
		}
		written += n
		p = p[n:]
	}
	return written, nil
}

func (w *RecordingWriter) Close() error {
	if w.closed {
		return w.err
	}
	w.closed = true
	if w.err == nil {
		w.err = w.frame(nil)
	}
	w.aead = nil
	return w.err
}

// Discard releases the encryption state without writing a completion frame.
func (w *RecordingWriter) Discard() {
	w.closed = true
	w.aead = nil
}

type RecordingReader struct {
	in       io.Reader
	aead     cipher.AEAD
	id       string
	header   [len(recordingMagic) + 4]byte
	seq      uint64
	pending  []byte
	finished bool
	err      error
}

// Close clears any unread decrypted frame and releases the cipher state.
func (r *RecordingReader) Close() error {
	Zeroize(r.pending)
	r.pending = nil
	r.aead = nil
	r.err = io.ErrClosedPipe
	return nil
}

func NewRecordingReader(in io.Reader, id string, key []byte) (*RecordingReader, error) {
	if in == nil || id == "" || len(key) != 32 {
		return nil, ErrInvalidRecording
	}
	var header [len(recordingMagic) + 4]byte
	if err := readRecordingBytes(in, header[:]); err != nil {
		return nil, err
	}
	if !bytes.Equal(header[:len(recordingMagic)], []byte(recordingMagic)) {
		return nil, ErrInvalidRecording
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &RecordingReader{in: in, aead: aead, id: id, header: header}, nil
}

func (r *RecordingReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(r.pending) != 0 {
		n := copy(p, r.pending)
		Zeroize(r.pending[:n])
		r.pending = r.pending[n:]
		return n, nil
	}
	if r.err != nil {
		return 0, r.err
	}
	if r.finished {
		return 0, io.EOF
	}
	var prefix [4]byte
	if err := readRecordingBytes(r.in, prefix[:]); err != nil {
		r.err = err
		return 0, r.err
	}
	size := binary.BigEndian.Uint32(prefix[:])
	if size < uint32(r.aead.Overhead()) || size > recordingFrameLimit+uint32(r.aead.Overhead()) || r.seq == ^uint64(0) {
		r.err = ErrInvalidRecording
		return 0, r.err
	}
	sealed := make([]byte, size)
	if err := readRecordingBytes(r.in, sealed); err != nil {
		r.err = err
		return 0, r.err
	}
	nonce, aad := recordingFrameParameters(r.id, r.header, r.seq, size)
	r.seq++
	plain, err := r.aead.Open(sealed[:0], nonce, sealed, aad)
	if err != nil {
		r.err = ErrInvalidRecording
		return 0, r.err
	}
	if len(plain) == 0 {
		var extra [1]byte
		n, err := io.ReadFull(r.in, extra[:])
		switch {
		case n != 0:
			r.err = ErrInvalidRecording
			return 0, r.err
		case err != io.EOF:
			r.err = err
			return 0, r.err
		}
		r.finished = true
		return 0, io.EOF
	}
	r.pending = plain
	return r.Read(p)
}

func readRecordingBytes(in io.Reader, dst []byte) error {
	_, err := io.ReadFull(in, dst)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return ErrInvalidRecording
	}
	return err
}
