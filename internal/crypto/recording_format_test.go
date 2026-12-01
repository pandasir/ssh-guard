package crypto

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
)

func TestRecordingFormatIntegrity(t *testing.T) {
	key := bytes.Repeat([]byte{17}, 32)
	vault := NewVault()
	if _, err := vault.Setup("recording-test-password"); err != nil {
		t.Fatal(err)
	}
	defer vault.Lock()
	wrapped, err := vault.WrapRecordingKey("session", key)
	if err != nil {
		t.Fatal(err)
	}
	unwrapped, err := vault.UnwrapRecordingKey("session", wrapped)
	if err != nil || !bytes.Equal(unwrapped, key) {
		t.Fatalf("key unwrap: %v", err)
	}
	defer Zeroize(unwrapped)
	data := bytes.Repeat([]byte("example output\n"), 4000)
	var encoded bytes.Buffer
	w, err := NewRecordingWriter(&encoded, "session", unwrapped)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	original := bytes.Clone(encoded.Bytes())
	decode := func(input []byte, id string, k []byte) ([]byte, error) {
		r, err := NewRecordingReader(bytes.NewReader(input), id, k)
		if err != nil {
			return nil, err
		}
		return io.ReadAll(r)
	}
	got, err := decode(original, "session", key)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("round trip: %v", err)
	}
	mutated := bytes.Clone(original)
	mutated[20] ^= 1
	first := len(recordingMagic) + 4
	frameSize := int(binary.BigEndian.Uint32(original[first:first+4])) + 4
	reordered := bytes.Clone(original)
	copy(reordered[first:first+frameSize], original[first+frameSize:first+2*frameSize])
	copy(reordered[first+frameSize:first+2*frameSize], original[first:first+frameSize])
	oversized := bytes.Clone(original)
	binary.BigEndian.PutUint32(oversized[first:first+4], recordingFrameLimit+17)
	for name, test := range map[string]struct {
		input []byte
		id    string
		key   []byte
	}{
		"tampered":         {mutated, "session", key},
		"reordered":        {reordered, "session", key},
		"oversized":        {oversized, "session", key},
		"wrong key":        {original, "session", bytes.Repeat([]byte{18}, 32)},
		"wrong id":         {original, "other", key},
		"truncated footer": {original[:len(original)-1], "session", key},
		"missing footer":   {original[:len(original)-20], "session", key},
		"trailing data":    {append(bytes.Clone(original), 1), "session", key},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := decode(test.input, test.id, test.key); !errors.Is(err, ErrInvalidRecording) {
				t.Fatalf("got %v", err)
			}
		})
	}
}
