package sshproxy

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/privatefile"
	"ssh-guard/internal/store"
)

const recordingSweepLockName = ".retention.lock"

// SweepRecordings returns whether the capacity target still requires cleanup.
func SweepRecordings(ctx context.Context, st *store.Store, vault *crypto.Vault, dir string) (bool, error) {
	policy, err := st.GetRecordingRetention(ctx)
	if err != nil || !policy.Enabled {
		return false, err
	}
	revision, err := vault.Revision()
	if err != nil {
		return false, err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return false, err
	}
	root, err := os.OpenRoot(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer root.Close()

	// Keep the capacity snapshot and all of its deletions in the same sweep,
	// including when another application instance shares this directory.
	sweepLock, err := lockRecordingSweep(ctx, filepath.Join(dir, recordingSweepLockName))
	if err != nil {
		return false, err
	}
	defer sweepLock.Close()
	policy, err = st.GetRecordingRetention(ctx)
	if err != nil || !policy.Enabled {
		return false, err
	}

	var total int64
	addSize := func(size int64) {
		if size > math.MaxInt64-total {
			total = math.MaxInt64
		} else {
			total += size
		}
	}
	walk := func(visit func(store.RetentionCandidate) error) error {
		var after int64 = -1 << 63
		var id string
		for {
			batch, err := st.RetentionCandidates(ctx, after, id)
			if err != nil {
				return err
			}
			for _, rec := range batch {
				if err := ctx.Err(); err != nil {
					return err
				}
				after, id = rec.SortTime, rec.ID
				if err := visit(rec); err != nil {
					return err
				}
			}
			if len(batch) < 32 {
				return nil
			}
		}
	}
	err = walk(func(candidate store.RetentionCandidate) error {
		name := managedRecordingName(dir, candidate.Recording)
		if name == "" {
			return nil
		}
		info, err := root.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			addSize(info.Size())
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	var afterPending string
	for {
		batch, err := st.PendingRecordings(ctx, afterPending)
		if err != nil {
			return false, err
		}
		for _, rec := range batch {
			afterPending = rec.ID
			if rec.State == store.RecordingStateFailed {
				continue
			}
			name := managedRecordingName(dir, rec)
			if name == "" {
				continue
			}
			// An abandoned writing row should not consume the budget for
			// healthy recordings while it awaits recovery.
			lock, err := privatefile.TryLock(filepath.Join(dir, name+".lock"))
			if err == nil {
				lock.Close()
				continue
			}
			if !errors.Is(err, privatefile.ErrLockBusy) {
				return false, err
			}
			final, finalErr := root.Lstat(name)
			if finalErr != nil && !errors.Is(finalErr, os.ErrNotExist) {
				return false, finalErr
			}
			part, partErr := root.Lstat(name + ".part")
			if partErr != nil && !errors.Is(partErr, os.ErrNotExist) {
				return false, partErr
			}
			if final != nil && final.Mode().IsRegular() {
				addSize(final.Size())
			}
			if part != nil && part.Mode().IsRegular() && (final == nil || !os.SameFile(final, part)) {
				addSize(part.Size())
			}
		}
		if len(batch) < 32 {
			break
		}
	}
	cutoff := time.Now().AddDate(0, 0, -int(policy.Days))
	err = walk(func(candidate store.RetentionCandidate) error {
		rec := candidate.Recording
		if rec.State != "deleting" && !(policy.Days > 0 && rec.EndedAt.Before(cutoff)) && !(policy.MaxBytes > 0 && total > policy.MaxBytes) {
			return nil
		}
		name := managedRecordingName(dir, rec)
		if name == "" {
			return nil
		}
		lock, err := privatefile.TryLock(filepath.Join(dir, name+".lock"))
		if err != nil {
			if errors.Is(err, privatefile.ErrLockBusy) {
				return nil
			}
			return err
		}
		defer lock.Close()
		info, err := root.Lstat(name)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil && !info.Mode().IsRegular() {
			return nil
		}
		claimed, err := st.MarkRecordingDeleting(ctx, vault, revision, policy, rec.ID)
		if err != nil || !claimed {
			return err
		}
		removed, err := st.RemoveDeletedRecording(ctx, vault, revision, policy, rec.ID, func() error {
			err := root.Remove(name)
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		})
		if err != nil {
			return err
		}
		if removed && info != nil {
			total -= info.Size()
		}
		return nil
	})
	return policy.MaxBytes > 0 && total > policy.MaxBytes, err
}

func managedRecordingName(dir string, rec store.Recording) string {
	if rec.ID == "" || rec.ID == "." || rec.ID == ".." || strings.ContainsAny(rec.ID, `/\`) {
		return ""
	}
	ext := ".cast"
	if rec.Format == "encrypted" {
		ext = ".cast.enc"
	} else if rec.Format != "cast" && rec.Format != "" {
		return ""
	}
	name := rec.ID + ext
	path, err := filepath.Abs(rec.FilePath)
	if err != nil || path != filepath.Join(dir, name) {
		return ""
	}
	return name
}

func lockRecordingSweep(ctx context.Context, path string) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	lock, err := privatefile.TryLock(path)
	if !errors.Is(err, privatefile.ErrLockBusy) {
		return lock, err
	}
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for errors.Is(err, privatefile.ErrLockBusy) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
			lock, err = privatefile.TryLock(path)
		}
	}
	return lock, err
}
