package crypto

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestLongRecordingStreamingBoundedMemory(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "long.enc"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	key := bytes.Repeat([]byte{9}, 32)
	writer, err := NewRecordingWriter(file, "long", key)
	if err != nil {
		t.Fatal(err)
	}
	chunk := bytes.Repeat([]byte("x"), 16<<10)
	runtime.GC()
	var start runtime.MemStats
	runtime.ReadMemStats(&start)
	for i := 0; i < 4096; i++ {
		if _, err := writer.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	reader, err := NewRecordingReader(file, "long", key)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	n, err := io.CopyBuffer(io.Discard, reader, make([]byte, 16<<10))
	if err != nil || n != 64<<20 {
		t.Fatalf("stream: %d %v", n, err)
	}
	runtime.GC()
	var end runtime.MemStats
	runtime.ReadMemStats(&end)
	if end.HeapAlloc > start.HeapAlloc+8<<20 {
		t.Fatalf("retained heap grew with stream: %d bytes", end.HeapAlloc-start.HeapAlloc)
	}
}
