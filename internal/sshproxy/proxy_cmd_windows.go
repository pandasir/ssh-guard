//go:build windows

package sshproxy

import "os/exec"

func prepareProxyCmdProcess(_ *exec.Cmd) {}

func terminateProxyCmdProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}
