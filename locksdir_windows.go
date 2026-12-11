// Copyright (c) 2026 Visvasity LLC

package runcmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// locksBase returns the per-user directory that holds the locks dirs of
// LocksDirFor: runcmd under the user's temporary directory, which Windows
// already makes private to the user; for LocalSystem it is the short
// C:\Windows\SystemTemp. ensureLocksBase creates it.
func locksBase() string {
	return filepath.Join(os.TempDir(), "runcmd")
}

// ensureLocksBase creates the locks base dir. Windows makes the user's
// temporary directory private, so it needs no checks.
func ensureLocksBase(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("could not create locks base dir %q: %w", dir, err)
	}
	return nil
}

// normalizePath lowercases path, because Windows file names are
// case-insensitive, so that every spelling of a data directory gets the same
// locks dir.
func normalizePath(path string) string {
	return strings.ToLower(path)
}

// checkLocksDir does not check a locks dir on Windows, where ownership is a
// matter of ACLs; the default locks dirs live in the user's temporary
// directory, which Windows makes private to the user.
func checkLocksDir(dir string) error {
	return nil
}
