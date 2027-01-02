package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RUNNER_TEMP belongs to the job. Keep the final path independent of the
// run number so absolute compiler input paths can hit the Go build cache.
func ciWorkspace(root string, patch []byte) string {
	temp := os.Getenv("RUNNER_TEMP")
	if !filepath.IsAbs(temp) || strings.ContainsAny(temp, "\r\n") {
		return ""
	}
	key := sha256.New()
	fmt.Fprintln(key, root, version)
	key.Write(patch)
	return filepath.Join(temp, fmt.Sprintf("ssh-guard-mygo-%x", key.Sum(nil)[:10]), "go.work")
}

// Even if a runner retains a temp directory, never reuse a different job's
// workspace. The completion stamp also detects edits to the go.work file.
func ciStamp(work string) (string, error) {
	data, err := os.ReadFile(work)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s/%s/%s/%x", os.Getenv("GITHUB_RUN_ID"), os.Getenv("GITHUB_RUN_ATTEMPT"), os.Getenv("GITHUB_JOB"), sha256.Sum256(data)), nil
}

func prepared(work string) bool {
	dir := filepath.Dir(work)
	for _, name := range []string{dir, filepath.Join(dir, "mygo")} {
		if info, err := os.Lstat(name); err != nil || !info.IsDir() {
			return false
		}
	}
	for _, name := range []string{work, filepath.Join(dir, ".prepared"), filepath.Join(dir, "mygo", "go.mod")} {
		if info, err := os.Lstat(name); err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	stamp, err := os.ReadFile(filepath.Join(dir, ".prepared"))
	if err != nil {
		return false
	}
	want, err := ciStamp(work)
	return err == nil && string(stamp) == want
}

func prepareCI(work, root, module string, patch []byte) error {
	if !prepared(work) {
		// Only a complete workspace becomes visible at the stable path. A
		// failure or a concurrent invocation never deletes an existing tree.
		dir := filepath.Dir(work)
		stage, err := os.MkdirTemp(filepath.Dir(dir), "ssh-guard-mygo-stage-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(stage)
		if err := stageModule(stage, root, module, patch); err != nil {
			return err
		}
		stamp, err := ciStamp(filepath.Join(stage, "go.work"))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(stage, ".prepared"), []byte(stamp), 0600); err != nil {
			return err
		}
		if err := os.Rename(stage, dir); err != nil && !prepared(work) {
			return fmt.Errorf("publish MyGo workspace: %w", err)
		}
	}
	// Actions reads UTF-8 environment files on every OS, including Windows.
	f, err := os.OpenFile(os.Getenv("GITHUB_ENV"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(f, "GOWORK="+work)
	return errors.Join(err, f.Close())
}
