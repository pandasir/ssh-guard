package sshproxy

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/privatefile"
	"ssh-guard/internal/store"
)

// ExportRecording writes a private staging file and publishes it only after
// the complete encrypted stream has been authenticated.
func ExportRecording(ctx context.Context, vault *crypto.Vault, rec store.Recording, destination string, overwrite bool) error {
	if ctx == nil || vault == nil {
		return errors.New("missing export context")
	}
	revision, err := vault.Revision()
	if err != nil {
		return err
	}
	destination, err = filepath.Abs(destination)
	if err != nil {
		return err
	}
	lock, err := privatefile.TryLock(rec.FilePath + ".lock")
	if err != nil {
		return err
	}
	defer lock.Close()
	source, err := privatefile.OpenRegular(rec.FilePath)
	if err != nil {
		return err
	}
	defer source.Close()
	sourceInfo, err := source.Stat()
	if err != nil {
		return err
	}
	var original os.FileInfo
	if target, err := os.Lstat(destination); err == nil {
		if !overwrite || !target.Mode().IsRegular() || os.SameFile(sourceInfo, target) {
			return errors.New("导出目标不可覆盖或与录像源相同")
		}
		original = target
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var input io.Reader = source
	if rec.Format == "encrypted" {
		if rec.State != "complete" {
			return crypto.ErrInvalidRecording
		}
		key, err := vault.UnwrapRecordingKey(rec.ID, rec.EncDEK)
		if err != nil {
			return err
		}
		reader, err := crypto.NewRecordingReader(source, rec.ID, key)
		crypto.Zeroize(key)
		if err != nil {
			return err
		}
		defer reader.Close()
		input = reader
	} else if rec.Format != "cast" && rec.Format != "" {
		return crypto.ErrInvalidRecording
	}
	staging := filepath.Join(filepath.Dir(destination), ".ssh-guard-export-"+rand.Text())
	file, err := privatefile.Create(staging, false)
	if err != nil {
		return err
	}
	defer os.Remove(staging)
	defer file.Close()
	buffer := make([]byte, 16<<10)
	defer crypto.Zeroize(buffer)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := input.Read(buffer)
		if n > 0 {
			written, writeErr := file.Write(buffer[:n])
			if writeErr != nil {
				return writeErr
			}
			if written != n {
				return io.ErrShortWrite
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return vault.CommitAt(revision, false, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if original != nil {
			current, err := os.Lstat(destination)
			if err != nil || !current.Mode().IsRegular() || !os.SameFile(original, current) {
				return errors.New("导出目标已发生变化")
			}
		}
		return privatefile.Publish(staging, destination, overwrite)
	})
}
