// Copyright (c) 2026 Visvasity LLC

//go:build !windows

package runcmd

import (
	"os"
	"path/filepath"
	"testing"
)

// TestEnsurePrivateDir verifies that a locks base dir is created private, and
// that one that others can access, or that is a symbolic link, is refused,
// since in /tmp another user may have created it.
func TestEnsurePrivateDir(t *testing.T) {
	dir := filepath.Join(testDir, "private")
	if _, err := ensurePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Errorf("want mode 0700, got %v", perm)
	}

	open := filepath.Join(testDir, "open")
	if err := os.Mkdir(open, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ensurePrivateDir(open); err == nil {
		t.Error("want an error for a directory that others can access")
	}

	link := filepath.Join(testDir, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if _, err := ensurePrivateDir(link); err == nil {
		t.Error("want an error for a symbolic link")
	}
}
