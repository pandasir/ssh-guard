package sshproxy

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/privatefile"
	"ssh-guard/internal/store"
)

// RecoverRecordings verifies interrupted encrypted recordings while holding
// each recording's process lock. Incomplete streams remain marked failed.
func RecoverRecordings(ctx context.Context, st *store.Store, vault *crypto.Vault, dir string) error {
	revision, err := vault.Revision()
	if err != nil {
		return err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	var after string
	for {
		batch, err := st.PendingRecordings(ctx, after)
		if err != nil {
			return err
		}
		for _, rec := range batch {
			after = rec.ID
			if err := ctx.Err(); err != nil {
				return err
			}
			if rec.ID == "" || rec.ID == "." || rec.ID == ".." || strings.ContainsAny(rec.ID, `/\`) {
				continue
			}
			final := filepath.Join(dir, rec.ID+".cast.enc")
			savedPath, err := filepath.Abs(rec.FilePath)
			if err != nil || savedPath != final {
				continue
			}
			lock, err := privatefile.TryLock(final + ".lock")
			if err != nil {
				continue
			}
			err = recoverRecording(ctx, st, vault, revision, rec, final)
			lock.Close()
			if errors.Is(err, context.Canceled) || errors.Is(err, crypto.ErrVaultLocked) {
				return err
			}
		}
		if len(batch) < 32 {
			return nil
		}
	}
}

func recoverRecording(ctx context.Context, st *store.Store, vault *crypto.Vault, revision uint64, rec store.Recording, final string) error {
	path := final
	f, err := privatefile.OpenRegular(path)
	if errors.Is(err, os.ErrNotExist) {
		path = final + ".part"
		f, err = privatefile.OpenRegular(path)
	}
	if err != nil {
		return err
	}
	defer f.Close()
	key, err := vault.UnwrapRecordingKey(rec.ID, rec.EncDEK)
	if err != nil {
		return err
	}
	reader, err := crypto.NewRecordingReader(f, rec.ID, key)
	crypto.Zeroize(key)
	if err != nil {
		return err
	}
	defer reader.Close()
	buffer := make([]byte, 16<<10)
	defer crypto.Zeroize(buffer)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err := reader.Read(buffer)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	err = st.CompleteRecordingRecovery(ctx, vault, revision, rec, info.Size(), func() error {
		if path == final {
			return nil
		}
		return privatefile.Publish(path, final, false)
	})
	if err == nil {
		_ = os.Remove(final + ".part")
	}
	return err
}
