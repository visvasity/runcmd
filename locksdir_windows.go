// Copyright (c) 2026 Visvasity LLC

package runcmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// locksBase returns, and creates, the per-user directory that holds the locks
// dirs of LocksDirFor: runcmd under the user's temporary directory, which
// Windows already makes private to the user; for LocalSystem it is the short
// C:\Windows\SystemTemp.
func locksBase() (string, error) {
	dir := filepath.Join(os.TempDir(), "runcmd")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("could not create locks base dir %q: %w", dir, err)
	}
	return dir, nil
}

// normalizePath lowercases path, because Windows file names are
// case-insensitive, so that every spelling of a data directory gets the same
// locks dir.
func normalizePath(path string) string {
	return strings.ToLower(path)
}
