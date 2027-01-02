package sshproxy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/privatefile"
	"ssh-guard/internal/store"
)

const (
	defaultCastWidth        = 100
	defaultCastHeight       = 26
	castScanInitBuf         = 64 * 1024
	castScanMaxBuf          = 4 * 1024 * 1024
	recorderShrinkThreshold = 32 * 1024
	jsonHexDigits           = "0123456789abcdef"
)

// CastHeader holds the asciinema v2 header metadata.
type CastHeader struct {
	Version   int               `json:"version"`
	Width     int               `json:"width"`
	Height    int               `json:"height"`
	Timestamp int64             `json:"timestamp"`
	Title     string            `json:"title,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
}

// CastEvent represents a single timestamped event in an asciinema v2 recording.
type CastEvent struct {
	Time float64
	Kind string
	Data string
}

type castStream uint8

const (
	castStdout castStream = iota
	castStderr
	castNotice
)

// CastRecorder writes terminal output in asciinema v2 (.cast) format.
// Only PTY output ("o") is recorded so passwords typed with echo disabled are never stored.
type CastRecorder struct {
	mu          sync.Mutex
	file        *os.File
	writer      *bufio.Writer
	lineBuf     bytes.Buffer
	tails       [2][]byte
	paused      atomic.Bool
	startTime   time.Time
	closed      bool
	filePath    string
	stagingPath string
	encrypted   *crypto.RecordingWriter
	writeErr    error
	lock        *os.File
}

// Bind the actual login and routing choices, independently of credentials that
// can be rewrapped during vault rotation. Quoting keeps field boundaries intact.
func recordingHostIdentity(host store.Host, fingerprint string) [sha256.Size]byte {
	mode := host.RouteMode
	if mode == "" {
		mode = store.RouteTCPJump
	}
	return sha256.Sum256(fmt.Appendf(nil, "%d %q %d %q %q %d %q %v %t %q %q %q %q %q",
		host.ID, host.Address, host.Port, host.Username, fingerprint, host.GroupID, mode, host.JumpIDs,
		host.IsJumpServer, host.PTYJumpConfig, host.ProxyKind, host.ProxyAddress, host.ProxyCmdBin, host.ProxyCmdArgs))
}

// Keep the binding in the database. The decrypted cast can be exported verbatim
// without disclosing the route, and recovery or rewrapping preserves the tag.
func recordingSourceTag(key []byte, id string, route []HostEndpoint, target store.Host) string {
	macKey, err := hkdf.Key(sha256.New, key, []byte(id), "ssh-guard recording source v1", sha256.Size)
	if err != nil {
		return "" // An unbound recording is eligible only for local processing.
	}
	defer crypto.Zeroize(macKey)
	mac := hmac.New(sha256.New, macKey)
	for i := range route {
		mac.Write(route[i].recordingID[:])
	}
	if target.RouteMode == store.RoutePTYJump {
		// The final SSH transport ends at the bastion in interactive mode.
		logicalTarget := recordingHostIdentity(target, "")
		mac.Write(logicalTarget[:])
	}
	return hex.EncodeToString(mac.Sum(nil))
}

// RecordingMatchesRoute checks the ordered route resolved from the saved host.
func RecordingMatchesRoute(rec store.Recording, vault *crypto.Vault, hosts []store.Host) bool {
	if vault == nil || rec.Format != "encrypted" || rec.SourceTag == "" || rec.HostID <= 0 || len(hosts) == 0 || hosts[len(hosts)-1].ID != rec.HostID {
		return false
	}
	key, err := vault.UnwrapRecordingKey(rec.ID, rec.EncDEK)
	if err != nil {
		return false
	}
	defer crypto.Zeroize(key)
	target := hosts[len(hosts)-1]
	if target.RouteMode == store.RoutePTYJump {
		hosts = hosts[:len(hosts)-1]
	}
	route := make([]HostEndpoint, len(hosts))
	for i, host := range hosts {
		route[i].recordingID = recordingHostIdentity(host, host.KnownHostFP)
	}
	return hmac.Equal([]byte(rec.SourceTag), []byte(recordingSourceTag(key, rec.ID, route, target)))
}

// NewEncryptedCastRecorder writes only authenticated ciphertext to a private staging file.
func NewEncryptedCastRecorder(dir, sessionID, title string, cols, rows int, key []byte) (*CastRecorder, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	final := filepath.Join(dir, sessionID+".cast.enc")
	staging := final + ".part"
	lock, err := privatefile.TryLock(final + ".lock")
	if err != nil {
		return nil, err
	}
	f, err := privatefile.CreateWithReadSharing(staging)
	if err != nil {
		lock.Close()
		return nil, err
	}
	enc, err := crypto.NewRecordingWriter(f, sessionID, key)
	if err != nil {
		f.Close()
		os.Remove(staging)
		lock.Close()
		return nil, err
	}
	now := time.Now()
	hdr := CastHeader{Version: 2, Width: cols, Height: rows, Timestamp: now.Unix(), Title: title, Env: map[string]string{"TERM": "xterm-256color"}}
	data, err := json.Marshal(hdr)
	if err != nil {
		f.Close()
		os.Remove(staging)
		lock.Close()
		return nil, err
	}
	bw := bufio.NewWriter(enc)
	if _, err = bw.Write(append(data, '\n')); err == nil {
		err = bw.Flush()
	}
	if err != nil {
		f.Close()
		os.Remove(staging)
		lock.Close()
		return nil, err
	}
	return &CastRecorder{file: f, writer: bw, encrypted: enc, startTime: now, filePath: final, stagingPath: staging, lock: lock}, nil
}

func NewCastRecorder(dir, sessionID, title string, cols, rows int) (*CastRecorder, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create recordings dir: %w", err)
	}
	fp := filepath.Join(dir, sessionID+".cast")
	f, err := os.OpenFile(fp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create cast file: %w", err)
	}

	now := time.Now()
	hdr := CastHeader{
		Version:   2,
		Width:     cols,
		Height:    rows,
		Timestamp: now.Unix(),
		Title:     title,
		Env:       map[string]string{"TERM": "xterm-256color"},
	}
	hdrBytes, err := json.Marshal(hdr)
	if err != nil {
		_ = f.Close()
		return nil, err
	}

	bw := bufio.NewWriter(f)
	if _, err := bw.Write(append(hdrBytes, '\n')); err != nil {
		_ = f.Close()
		return nil, err
	}
	_ = bw.Flush()

	return &CastRecorder{
		file:      f,
		writer:    bw,
		startTime: now,
		filePath:  fp,
	}, nil
}

func (r *CastRecorder) RecordOutput(data []byte) {
	r.recordOutput(castStdout, data)
}

// Each SSH pipe has its own UTF-8 boundary. A local notice is already a
// complete message and must not consume either pipe's partial character.
func (r *CastRecorder) recordOutput(stream castStream, data []byte) {
	if len(data) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.paused.Load() {
		return
	}
	if stream == castNotice {
		r.writeEventLocked(data)
		return
	}
	tail := r.tails[stream]
	// Complete at most one rune from the previous read. A new leading byte
	// ends a malformed sequence and belongs to the next character.
	if len(tail) != 0 {
		for len(data) > 0 && !utf8.RuneStart(data[0]) && !utf8.FullRune(tail) {
			tail = append(tail, data[0])
			data = data[1:]
		}
		if len(data) == 0 && !utf8.FullRune(tail) {
			r.tails[stream] = tail
			return
		}
		r.writeEventLocked(tail)
		tail = tail[:0]
	}
	// An incomplete UTF-8 encoding occupies at most three trailing bytes.
	for i := max(0, len(data)-utf8.UTFMax+1); i < len(data); i++ {
		if !utf8.FullRune(data[i:]) {
			tail = append(tail, data[i:]...)
			data = data[:i]
			break
		}
	}
	r.tails[stream] = tail
	r.writeEventLocked(data)
}

func (r *CastRecorder) flushTailsLocked() {
	for i, tail := range r.tails {
		r.writeEventLocked(tail)
		r.tails[i] = nil
	}
}

func (r *CastRecorder) setPaused(paused bool) (changed bool, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return false, io.ErrClosedPipe
	}
	if r.paused.Swap(paused) == paused {
		return false, nil
	}
	if paused {
		r.flushTailsLocked()
	}
	return true, nil
}

func (r *CastRecorder) writeEventLocked(data []byte) {
	if len(data) == 0 || r.writeErr != nil {
		return
	}
	elapsed := time.Since(r.startTime).Seconds()
	if elapsed < 0 || math.IsNaN(elapsed) || math.IsInf(elapsed, 0) {
		elapsed = 0
	}

	r.lineBuf.Reset()
	r.lineBuf.WriteByte('[')
	var numBuf [32]byte
	r.lineBuf.Write(strconv.AppendFloat(numBuf[:0], elapsed, 'f', 6, 64))
	r.lineBuf.WriteString(`,"o",`)
	appendJSONString(&r.lineBuf, data)
	r.lineBuf.WriteString("]\n")

	_, r.writeErr = r.writer.Write(r.lineBuf.Bytes())
	if r.lineBuf.Cap() > recorderShrinkThreshold {
		r.lineBuf = bytes.Buffer{}
	}
}

func appendJSONString(buf *bytes.Buffer, data []byte) {
	buf.WriteByte('"')
	start := 0
	for i := 0; i < len(data); {
		if b := data[i]; b < utf8.RuneSelf {
			if b >= 0x20 && b != '"' && b != '\\' {
				i++
				continue
			}
			if start < i {
				buf.Write(data[start:i])
			}
			switch b {
			case '"', '\\':
				buf.WriteByte('\\')
				buf.WriteByte(b)
			case '\n':
				buf.WriteString(`\n`)
			case '\r':
				buf.WriteString(`\r`)
			case '\t':
				buf.WriteString(`\t`)
			default:
				buf.WriteString(`\u00`)
				buf.WriteByte(jsonHexDigits[b>>4])
				buf.WriteByte(jsonHexDigits[b&0x0f])
			}
			i++
			start = i
			continue
		}
		r, size := utf8.DecodeRune(data[i:])
		if r == utf8.RuneError && size == 1 {
			if start < i {
				buf.Write(data[start:i])
			}
			buf.WriteString(`\ufffd`)
			i++
			start = i
			continue
		}
		if r == '\u2028' || r == '\u2029' {
			if start < i {
				buf.Write(data[start:i])
			}
			buf.WriteString(`\u202`)
			buf.WriteByte(jsonHexDigits[r&0x0f])
			i += size
			start = i
			continue
		}
		i += size
	}
	if start < len(data) {
		buf.Write(data[start:])
	}
	buf.WriteByte('"')
}

func (r *CastRecorder) FilePath() string {
	return r.filePath
}

func (r *CastRecorder) Close() (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return 0, nil
	}
	r.flushTailsLocked()
	r.closed = true
	r.lineBuf = bytes.Buffer{}
	err := r.writeErr
	if flushErr := r.writer.Flush(); err == nil {
		err = flushErr
	}
	if r.encrypted != nil {
		if err == nil {
			err = r.encrypted.Close()
		} else {
			r.encrypted.Discard()
		}
		if err == nil {
			err = r.file.Sync()
		}
	}
	info, _ := r.file.Stat()
	var size int64
	if info != nil {
		size = info.Size()
	}
	if closeErr := r.file.Close(); err == nil {
		err = closeErr
	}
	if r.encrypted != nil && err == nil {
		err = privatefile.Publish(r.stagingPath, r.filePath, false)
		if err == nil {
			if removeErr := os.Remove(r.stagingPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				err = removeErr
			}
		}
	}
	return size, err
}

func (r *CastRecorder) abort() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.closed = true
		if r.encrypted != nil {
			r.encrypted.Discard()
		}
		_ = r.file.Close()
		_ = os.Remove(r.stagingPath)
	}
	if r.lock != nil {
		_ = r.lock.Close()
		r.lock = nil
	}
}

func (r *CastRecorder) releaseLock() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lock != nil {
		_ = r.lock.Close()
		r.lock = nil
	}
}

// CastReader streams an asciinema v2 (.cast) recording line by line without
// decoding the full file into memory at once.
type CastReader struct {
	closer  io.Closer
	scanner *bufio.Scanner
	header  CastHeader
}

// OpenCastReader opens a .cast file on disk and parses its asciinema v2 header.
func OpenCastReader(path string) (*CastReader, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	cr, err := NewCastReader(f)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	cr.closer = f
	return cr, nil
}

func OpenRecordingReader(rec store.Recording, vault *crypto.Vault) (*CastReader, error) {
	if vault == nil || !vault.IsUnlocked() {
		return nil, crypto.ErrVaultLocked
	}
	lock, err := privatefile.TryLock(rec.FilePath + ".lock")
	if err != nil {
		return nil, err
	}
	if rec.Format == "" || rec.Format == "cast" {
		reader, err := OpenCastReader(rec.FilePath)
		if err != nil {
			lock.Close()
			return nil, err
		}
		reader.closer = &recordingCloser{file: reader.closer, lock: lock}
		return reader, nil
	}
	if rec.Format != "encrypted" || rec.State != "complete" {
		lock.Close()
		return nil, crypto.ErrInvalidRecording
	}
	key, err := vault.UnwrapRecordingKey(rec.ID, rec.EncDEK)
	if err != nil {
		lock.Close()
		return nil, err
	}
	defer crypto.Zeroize(key)
	f, err := privatefile.OpenRegular(rec.FilePath)
	if err != nil {
		lock.Close()
		return nil, err
	}
	reader, err := crypto.NewRecordingReader(f, rec.ID, key)
	if err != nil {
		f.Close()
		lock.Close()
		return nil, err
	}
	cast, err := NewCastReader(reader)
	if err != nil {
		f.Close()
		lock.Close()
		reader.Close()
		return nil, err
	}
	cast.closer = &recordingCloser{file: f, lock: lock, secret: reader}
	return cast, nil
}

type recordingCloser struct {
	file   io.Closer
	lock   *os.File
	secret io.Closer
}

func (c *recordingCloser) Close() error {
	if c.secret != nil {
		_ = c.secret.Close()
	}
	err := c.file.Close()
	if lockErr := c.lock.Close(); err == nil {
		err = lockErr
	}
	return err
}

// NewCastReader constructs a streaming CastReader from any io.Reader and parses
// the first non-empty line as the asciinema v2 header.
func NewCastReader(r io.Reader) (*CastReader, error) {
	if r == nil {
		return nil, errors.New("nil cast reader")
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, castScanInitBuf), castScanMaxBuf)

	var hdr CastHeader
	foundHeader := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if err := json.Unmarshal([]byte(line), &hdr); err != nil {
			return nil, fmt.Errorf("parse cast header: %w", err)
		}
		foundHeader = true
		break
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read cast header: %w", err)
	}
	if !foundHeader {
		return nil, errors.New("empty cast recording")
	}
	if hdr.Width <= 0 {
		hdr.Width = defaultCastWidth
	}
	if hdr.Height <= 0 {
		hdr.Height = defaultCastHeight
	}
	return &CastReader{
		scanner: sc,
		header:  hdr,
	}, nil
}

// Header returns the parsed asciinema v2 header metadata.
func (r *CastReader) Header() CastHeader {
	return r.header
}

// Next returns the next output ("o") event from the recording stream, or io.EOF.
func (r *CastReader) Next() (CastEvent, error) {
	return r.next(nil)
}

// NextChecked is for evidence extraction. Unlike interactive replay it must
// fail on a broken event and allow cancellation even in a run of input events.
func (r *CastReader) NextChecked(ctx context.Context) (CastEvent, error) {
	if ctx == nil || r.header.Version != 2 {
		return CastEvent{}, crypto.ErrInvalidRecording
	}
	return r.next(ctx)
}

func (r *CastReader) next(ctx context.Context) (CastEvent, error) {
	for r.scanner.Scan() {
		if ctx != nil && ctx.Err() != nil {
			return CastEvent{}, ctx.Err()
		}
		line := bytes.TrimSpace(r.scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var raw [4]json.RawMessage
		var event CastEvent
		if json.Unmarshal(line, &raw) != nil || json.Unmarshal(raw[0], &event.Time) != nil ||
			json.Unmarshal(raw[1], &event.Kind) != nil || json.Unmarshal(raw[2], &event.Data) != nil {
			if ctx != nil {
				return CastEvent{}, crypto.ErrInvalidRecording
			}
			continue
		}
		if ctx != nil && (raw[3] != nil || !utf8.Valid(line) || event.Time < 0 || bytes.Equal(raw[0], []byte("null")) || event.Kind == "" || raw[2][0] != '"') {
			return CastEvent{}, crypto.ErrInvalidRecording
		}
		if event.Kind == "o" {
			return event, nil
		}
	}
	if err := r.scanner.Err(); err != nil {
		return CastEvent{}, err
	}
	return CastEvent{}, io.EOF
}

// Close releases the underlying file if opened via OpenCastReader.
func (r *CastReader) Close() error {
	if r.closer != nil {
		return r.closer.Close()
	}
	return nil
}
