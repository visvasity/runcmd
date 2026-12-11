// Copyright (c) 2026 Visvasity LLC

//go:build !windows

package runcmd

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

// locksBase returns, and creates, the private per-user directory that holds
// the locks dirs of LocksDirFor. On Linux it is the runtime directory that
// systemd provides each logged-in user ($XDG_RUNTIME_DIR), or /run for root,
// which are private and cleared at logout or reboot. Elsewhere, and when those
// are missing, it is /tmp/runcmd-<uid>; macOS's per-user temporary directory
// would be private too, but is too long for socket paths.
func locksBase() (string, error) {
	uid := os.Getuid()
	if runtime.GOOS == "linux" {
		if uid == 0 {
			if _, err := os.Stat("/run"); err == nil {
				return ensurePrivateDir("/run/runcmd")
			} else {
				slog.Warn("could not use /run for the locks dirs; using /tmp instead", "err", err)
			}
		} else if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
			// It may be set but missing, as after su without a login.
			if _, err := os.Stat(dir); err == nil {
				return ensurePrivateDir(filepath.Join(dir, "runcmd"))
			} else {
				slog.Warn("could not use $XDG_RUNTIME_DIR for the locks dirs; using /tmp instead", "dir", dir, "err", err)
			}
		}
	}
	return ensurePrivateDir(filepath.Join("/tmp", fmt.Sprintf("runcmd-%d", uid)))
}

// ensurePrivateDir creates dir with mode 0700 if it does not exist, and checks
// that it is a directory, not a symbolic link, owned by the current user and
// not accessible to others. In a shared directory like /tmp, another user may
// have created it first to block or impersonate this user's services.
func ensurePrivateDir(dir string) (string, error) {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", fmt.Errorf("could not create locks base dir %q: %w", dir, err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", fmt.Errorf("could not check locks base dir %q: %w", dir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("locks base dir %q is not a directory", dir)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", fmt.Errorf("could not read the owner of locks base dir %q", dir)
	}
	if int(stat.Uid) != os.Getuid() {
		return "", fmt.Errorf("locks base dir %q is owned by uid %d, not by the current user (uid %d)", dir, stat.Uid, os.Getuid())
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("locks base dir %q has mode %v, but must not be accessible to others", dir, info.Mode().Perm())
	}
	return dir, nil
}

// normalizePath returns path unchanged: Unix file names are case-sensitive.
func normalizePath(path string) string {
	return path
}
