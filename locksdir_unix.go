// Copyright (c) 2026 Visvasity LLC

//go:build !windows

package runcmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// locksBaseRoot is the directory that holds the per-user locks base dirs. It
// is a var so tests can use a directory of their own.
var locksBaseRoot = "/tmp"

// locksBase returns the per-user directory that holds the locks dirs of
// LocksDirFor, /tmp/runcmd-<uid>; it is short, so that socket paths fit, which
// the per-user temporary directory of macOS would not. Since other users can
// create it first in /tmp, ensureLocksBase creates it and checks it.
func locksBase() string {
	return filepath.Join(locksBaseRoot, fmt.Sprintf("runcmd-%d", os.Getuid()))
}

// ensureLocksBase creates the locks base dir with mode 0700 if it does not
// exist, and checks that the current user owns it: in a shared directory like
// /tmp, another user may have created it first to block or impersonate this
// user's services.
func ensureLocksBase(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("could not create locks base dir %q: %w", dir, err)
	}
	return checkOwner("locks base dir", dir)
}

// checkLocksDir checks that the current user owns a locks dir, since whoever
// owns it can replace its sockets, and with them hold the lock, receive the
// startup reports and shut the service down.
func checkLocksDir(dir string) error {
	return checkOwner("locks dir", dir)
}

// checkOwner checks that the current user owns path, which is a what. It does
// not follow a symbolic link, so a link that another user planted fails.
func checkOwner(what, path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("could not check %s %q: %w", what, path, err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("could not read the owner of %s %q", what, path)
	}
	if int(stat.Uid) != os.Getuid() {
		return fmt.Errorf("%s %q is owned by uid %d, not by the current user (uid %d)", what, path, stat.Uid, os.Getuid())
	}
	return nil
}

// normalizePath returns path unchanged: Unix file names are case-sensitive.
func normalizePath(path string) string {
	return path
}
