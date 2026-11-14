// Copyright (c) 2025 Visvasity LLC

//go:build !windows

package runcmd

import (
	"os/exec"
	"syscall"
)

// daemonEnv names the environment variables a background daemon inherits from
// the foreground process. TMPDIR is required so that the daemon resolves the
// same default locks dir (os.TempDir) as the foreground; macOS sets a per-user
// TMPDIR.
var daemonEnv = []string{"PATH", "USER", "HOME", "TMPDIR"}

// startDetached starts cmd as a background daemon in a new session, detached
// from the foreground process's terminal. It returns the started command.
func startDetached(cmd *exec.Cmd) (*exec.Cmd, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid: true,
	}
	return cmd, cmd.Start()
}
