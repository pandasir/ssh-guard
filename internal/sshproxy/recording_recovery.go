package sshproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/privatefile"
	"ssh-guard/internal/store"
)

var errRecordingMissing = errors.New("找不到录像或暂存文件")

// RecoverRecordings verifies interrupted encrypted recordings while holding
// each recording's process lock. It distinguishes incomplete files from
// errors that may be resolved by retrying.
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
	var firstError error
	failures := 0
	report := func(id string, err error) {
		failures++
		if firstError == nil {
			firstError = fmt.Errorf("录像 %s: %w", id, err)
		}
	}
	for {
		batch, err := st.PendingRecordings(ctx, after)
		if err != nil {
			return err
		}
		if after == "" && len(batch) != 0 {
			if err := os.MkdirAll(dir, 0700); err != nil {
				return err
			}
		}
		for _, rec := range batch {
			after = rec.ID
			if err := ctx.Err(); err != nil {
				return err
			}
			name := managedRecordingName(dir, rec)
			if name == "" {
				report(rec.ID, errors.New("录像路径不在受管目录内"))
				continue
			}
			final := filepath.Join(dir, name)
			lock, err := privatefile.TryLock(final + ".lock")
			if errors.Is(err, privatefile.ErrLockBusy) {
				continue
			}
			if err != nil {
				report(rec.ID, err)
				continue
			}
			err = recoverRecording(ctx, st, vault, revision, rec, final)
			if err != nil && ctx.Err() == nil && !errors.Is(err, crypto.ErrVaultLocked) && !errors.Is(err, store.ErrVaultChanged) {
				damaged := errors.Is(err, crypto.ErrInvalidRecording) || errors.Is(err, errRecordingMissing) || errors.Is(err, crypto.ErrCorruptedCipher)
				if stateErr := st.MarkRecordingRecoveryFailure(ctx, vault, revision, rec, damaged); stateErr != nil {
					err = errors.Join(err, stateErr)
				} else if damaged {
					err = nil
				}
			}
			lock.Close()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, crypto.ErrVaultLocked) {
				return err
			}
			if err != nil {
				report(rec.ID, err)
			}
		}
		if len(batch) < 32 {
			if failures > 1 {
				return fmt.Errorf("有 %d 份录像恢复失败，首个错误为 %w", failures, firstError)
			}
			return firstError
		}
	}
}

func recoverRecording(ctx context.Context, st *store.Store, vault *crypto.Vault, revision uint64, rec store.Recording, final string) error {
	path := final
	size, err := authenticateRecordingFile(ctx, vault, rec, path)
	if errors.Is(err, errRecordingMissing) || errors.Is(err, crypto.ErrInvalidRecording) {
		finalDamaged := errors.Is(err, crypto.ErrInvalidRecording)
		path = final + ".part"
		size, err = authenticateRecordingFile(ctx, vault, rec, path)
		if finalDamaged && err == nil {
			return errors.New("暂存录像可恢复，但目标位置已有损坏文件")
		}
	}
	if err != nil {
		return err
	}
	err = st.CompleteRecordingRecovery(ctx, vault, revision, rec, size, func() error {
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

func authenticateRecordingFile(ctx context.Context, vault *crypto.Vault, rec store.Recording, path string) (int64, error) {
	f, err := privatefile.OpenRegular(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, errRecordingMissing
	}
	if err != nil {
		return 0, err
	}
	defer f.Close()
	key, err := vault.UnwrapRecordingKey(rec.ID, rec.EncDEK)
	if err != nil {
		return 0, err
	}
	reader, err := crypto.NewRecordingReader(f, rec.ID, key)
	crypto.Zeroize(key)
	if err != nil {
		return 0, err
	}
	defer reader.Close()
	buffer := make([]byte, 16<<10)
	defer crypto.Zeroize(buffer)
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		_, err := reader.Read(buffer)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, err
		}
	}
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), f.Close()
}

// DeleteDamagedRecording removes only the files belonging to a confirmed
// damaged managed recording. A failed deletion can be retried.
func DeleteDamagedRecording(ctx context.Context, st *store.Store, vault *crypto.Vault, dir string, rec store.Recording) error {
	revision, err := vault.Revision()
	if err != nil {
		return err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	name := managedRecordingName(dir, rec)
	if name == "" || rec.Format != "encrypted" || rec.State != store.RecordingStateDamaged {
		return errors.New("仅可清理受管目录内已确认损坏或缺失的录像")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	lock, err := privatefile.TryLock(filepath.Join(dir, name+".lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	return st.RemoveDamagedRecording(ctx, vault, revision, rec, func() error {
		files := []string{name, name + ".part"}
		for _, file := range files {
			info, err := root.Lstat(file)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return errors.New("录像路径含链接或特殊文件，无法清理")
			}
		}
		for _, file := range files {
			if err := root.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		return nil
	})
}
