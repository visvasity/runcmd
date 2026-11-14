// Copyright (c) 2026 Visvasity LLC

package runcmd

import (
	"errors"
	"log/slog"
	"os/exec"
	"syscall"
)

// daemonEnv names the environment variables a background daemon inherits from
// the foreground process. Windows needs more than Unix: os.TempDir (the default
// locks dir) is derived from TMP, TEMP or USERPROFILE, so without them the
// daemon would look for its locks in a different directory than the
// foreground process waiting for its report.
var daemonEnv = []string{
	"PATH",
	"PATHEXT",
	"SystemRoot",
	"SystemDrive",
	"ComSpec",
	"USERNAME",
	"USERPROFILE",
	"TEMP",
	"TMP",
	"APPDATA",
	"LOCALAPPDATA",
}

// Process creation flags that are not defined by the syscall package.
const (
	detachedProcess        = 0x00000008 // DETACHED_PROCESS
	createBreakawayFromJob = 0x01000000 // CREATE_BREAKAWAY_FROM_JOB
)

// startDetached starts cmd as a background daemon detached from the foreground
// process's console, which is the Windows equivalent of starting a new session.
//
// The daemon also breaks away from the foreground process's job object, if
// any. Launchers like sshd run each session in a job object that kills all its
// processes when the session ends, which would take the daemon down with it.
// When the job does not permit breakaway, process creation fails with
// ERROR_ACCESS_DENIED, so the daemon is started inside the job instead. It
// returns the started command, which may differ from cmd.
func startDetached(cmd *exec.Cmd) (*exec.Cmd, error) {
	flags := uint32(syscall.CREATE_NEW_PROCESS_GROUP | detachedProcess)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags | createBreakawayFromJob}
	err := cmd.Start()
	if err == nil || !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		return cmd, err
	}
	slog.Warn("foreground: job object does not permit breakaway; background process will end with the job", "err", err)

	retry := exec.Command(cmd.Path, cmd.Args[1:]...)
	retry.Env, retry.Dir = cmd.Env, cmd.Dir
	retry.Stdin, retry.Stdout, retry.Stderr = cmd.Stdin, cmd.Stdout, cmd.Stderr
	retry.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags}
	return retry, retry.Start()
}
