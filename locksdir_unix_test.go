// Copyright (c) 2026 Visvasity LLC

//go:build !windows

package runcmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/visvasity/cli"
)

// TestEnsureLocksBase verifies that the locks base dir is created with mode
// 0700 when it does not exist.
func TestEnsureLocksBase(t *testing.T) {
	dir := filepath.Join(testDir, "base")
	if err := ensureLocksBase(dir); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Errorf("want mode 0700, got %v", perm)
	}
}

// TestLocksDirOwner verifies that the run command refuses a locks dir that
// another user owns, using the root directory, which root owns, and accepts
// one that the current user owns.
func TestLocksDirOwner(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root owns the root directory")
	}
	own := filepath.Join(testDir, "locks-own")
	if err := os.Mkdir(own, 0o755); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		dir     string
		wantErr string
	}{
		{own, ""},
		{"/", "owned by uid 0"},
	}
	for _, test := range tests {
		ran := false
		runner := func(ctx context.Context, args []string) error {
			ran = true
			return nil
		}
		cmd := &TestLocksDirCmd{TestRunCmd: TestRunCmd{runner: runner}, locksDir: test.dir}
		err := cli.Run(context.Background(), []cli.Command{Wrap(cmd)}, []string{"run"})
		if test.wantErr == "" {
			if err != nil || !ran {
				t.Errorf("%s: want the service to run, got %v", test.dir, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), test.wantErr) || ran {
			t.Errorf("%s: want an error containing %q, got %v", test.dir, test.wantErr, err)
		}
	}
}

// useLocksBaseRoot makes the per-user locks base dir, the default locks dir,
// live under dir.
func useLocksBaseRoot(dir string) {
	locksBaseRoot = dir
}
