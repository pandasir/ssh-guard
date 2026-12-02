// Command with-mygo-patch runs Go with the repository's patch to the pinned MyGo module.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

const (
	modulePath = "github.com/egoist/mygo"
	version    = "v0.10.0"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./scripts/with-mygo-patch <go command> [args...]")
		os.Exit(2)
	}
	if err := run(); err != nil {
		var status *exec.ExitError
		if errors.As(err, &status) {
			os.Exit(status.ExitCode())
		}
		fmt.Fprintln(os.Stderr, "with-mygo-patch:", err)
		os.Exit(1)
	}
}

func run() error {
	var module struct {
		Version string
		Dir     string
		Replace *json.RawMessage
	}
	info := exec.Command("go", "list", "-m", "-json", modulePath)
	info.Stderr = os.Stderr
	out, err := info.Output()
	if err != nil {
		return fmt.Errorf("inspect MyGo module: %w", err)
	}
	if err := json.Unmarshal(out, &module); err != nil {
		return err
	}
	if module.Version != version || module.Replace != nil {
		return fmt.Errorf("patch requires an unmodified %s requirement at %s", modulePath, version)
	}
	if module.Dir == "" {
		download := exec.Command("go", "mod", "download", "-json", modulePath+"@"+version)
		download.Stderr = os.Stderr
		out, err := download.Output()
		if err != nil {
			return fmt.Errorf("download pinned MyGo module: %w", err)
		}
		if err := json.Unmarshal(out, &module); err != nil {
			return err
		}
	}

	stage, err := os.MkdirTemp("", "ssh-guard-mygo-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	chdir, err := os.Getwd()
	if err != nil {
		return err
	}
	patch := filepath.Join(chdir, "patches", "mygo-"+version+".patch")
	localModule := filepath.Join(stage, "mygo")
	if err := os.CopyFS(localModule, os.DirFS(module.Dir)); err != nil {
		return fmt.Errorf("stage MyGo module: %w", err)
	}
	apply := exec.Command("git", "apply", "--no-index", patch)
	apply.Dir, apply.Stderr = localModule, os.Stderr
	if err := apply.Run(); err != nil {
		return fmt.Errorf("apply %s: %w", patch, err)
	}

	// A temporary workspace lets the MyGo CLI and the Go processes that
	// it starts use the same patch, leaving go.mod and the module cache intact.
	init := exec.Command("go", "work", "init", chdir)
	init.Dir, init.Stderr = stage, os.Stderr
	init.Env = cmdEnv(init, "GOWORK=off")
	if err := init.Run(); err != nil {
		return fmt.Errorf("initialize temporary Go workspace: %w", err)
	}
	work := filepath.Join(stage, "go.work")
	edit := exec.Command("go", "work", "edit", "-replace="+modulePath+"@"+version+"=./mygo", work)
	edit.Stderr = os.Stderr
	if err := edit.Run(); err != nil {
		return fmt.Errorf("configure patched module: %w", err)
	}
	cmd := exec.Command("go", os.Args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = cmdEnv(cmd, "GOWORK="+work)
	return cmd.Run()
}

func cmdEnv(cmd *exec.Cmd, override string) []string {
	return append(cmd.Environ(), override) // os/exec uses the last duplicate.
}
