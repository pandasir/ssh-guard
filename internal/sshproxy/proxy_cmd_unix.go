//go:build !windows

package sshproxy

import (
	"os/exec"
	"syscall"
)

func prepareProxyCmdProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func terminateProxyCmdProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	// Kill the entire process group so helper child processes spawned by the
	// CLI gateway cannot linger as orphans.
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	_ = cmd.Process.Kill()
}
