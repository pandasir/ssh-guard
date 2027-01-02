package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A small synthetic module exercises real git apply and go work commands
// without downloading MyGo or touching the caller's Go workspace.
func TestPrepareCI(t *testing.T) {
	temp := t.TempDir()
	root := filepath.Join(temp, "checkout with spaces")
	module := filepath.Join(temp, "original")
	runner := filepath.Join(temp, "runner 临时目录")
	for _, dir := range []string{root, module, runner} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	write(filepath.Join(root, "go.mod"), "module local.test/example\n\ngo 1.22\n\nrequire "+modulePath+" "+version+"\n")
	write(filepath.Join(module, "go.mod"), "module "+modulePath+"\n\ngo 1.22\n")
	local := filepath.Join(root, "go.work")
	write(local, "go 1.22\n\nuse .\n")
	env := filepath.Join(runner, "env")
	write(env, "PREVIOUS=ok\n")
	t.Setenv("RUNNER_TEMP", runner)
	t.Setenv("GITHUB_ENV", env)
	t.Setenv("GITHUB_JOB", "job-a")
	t.Setenv("GOWORK", local)
	t.Setenv("GOFLAGS", "")
	patch := []byte("diff --git a/file.txt b/file.txt\n--- a/file.txt\n+++ b/file.txt\n@@ -1 +1 @@\n-old\n+patched\n")
	work := ciWorkspace(root, patch)
	if !filepath.IsAbs(work) || work == ciWorkspace(root, []byte("changed")) {
		t.Fatal("missing patch identity")
	}
	if err := prepareCI(work, root, module, patch); err == nil {
		t.Fatal("applied to a missing file")
	}
	if _, err := os.Stat(filepath.Dir(work)); !errors.Is(err, os.ErrNotExist) || read(env) != "PREVIOUS=ok\n" {
		t.Fatal("failed preparation published partial work")
	}
	write(filepath.Join(module, "file.txt"), "old\n")
	if err := prepareCI(work, root, module, patch); err != nil {
		t.Fatal(err)
	}
	if !prepared(work) || read(env) != "PREVIOUS=ok\nGOWORK="+work+"\n" || read(filepath.Join(filepath.Dir(work), "mygo", "file.txt")) != "patched\n" {
		t.Fatal("workspace not exported")
	}
	if read(filepath.Join(module, "file.txt")) != "old\n" || read(local) != "go 1.22\n\nuse .\n" {
		t.Fatal("changed the source or local workspace")
	}
	// A same-job retry needs neither a fresh copy nor another patch.
	if err := prepareCI(work, root, "", patch); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GITHUB_JOB", "job-b")
	if prepared(work) || ciWorkspace(root, patch) != work {
		t.Fatal("job identity must be separate from the stable cache path")
	}
	t.Setenv("GITHUB_JOB", "job-a")
	write(work, strings.ReplaceAll(read(work), "./mygo", "./other"))
	if prepared(work) {
		t.Fatal("accepted a changed replacement")
	}
}
