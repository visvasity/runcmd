// Copyright (c) 2026 Visvasity LLC

package runcmd

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/visvasity/cli"
)

// TestLocksDirSamePath verifies that every path to a data directory gives the
// same locks dir, before and after the directory is created, and that
// different data directories get different ones.
func TestLocksDirSamePath(t *testing.T) {
	base, err := os.MkdirTemp(testDir, "base")
	if err != nil {
		t.Fatal(err)
	}
	parent, err := os.MkdirTemp(testDir, "data")
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(parent, "data")

	before, err := locksDirIn(base, data)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(data, 0o700); err != nil {
		t.Fatal(err)
	}

	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	spellings := []string{data, data + string(filepath.Separator), filepath.Join(data, "x", "..")}
	if rel, err := filepath.Rel(wd, data); err == nil {
		spellings = append(spellings, rel)
	}
	if runtime.GOOS == "windows" {
		spellings = append(spellings, strings.ToUpper(data))
	} else {
		link := filepath.Join(parent, "link")
		if err := os.Symlink(data, link); err != nil {
			t.Fatal(err)
		}
		spellings = append(spellings, link)
	}
	for _, spelling := range spellings {
		got, err := locksDirIn(base, spelling)
		if err != nil {
			t.Fatalf("%s: %v", spelling, err)
		}
		if got != before {
			t.Errorf("%s: got locks dir %s, want %s", spelling, got, before)
		}
	}

	other, err := locksDirIn(base, parent)
	if err != nil {
		t.Fatal(err)
	}
	if other == before {
		t.Errorf("different data directories got the same locks dir %s", other)
	}
	if _, err := locksDirIn(base, ""); err == nil {
		t.Error("want an error for an empty data directory")
	}
}

// TestLocksDirFor verifies that a service using LocksDirFor creates its lock
// sockets in the derived directory, under the per-user base, and that the
// socket path is well within the platform limit.
func TestLocksDirFor(t *testing.T) {
	data, err := os.MkdirTemp(testDir, "data")
	if err != nil {
		t.Fatal(err)
	}
	locksDir, err := LocksDirFor(data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(locksDir) })

	base, err := locksBase()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(locksDir) != base {
		t.Errorf("locks dir %s is not under the base %s", locksDir, base)
	}

	sock := filepath.Join(locksDir, "service.sock")
	// The temporary name adds the PID, up to 7 digits.
	if n := len(sock) + len(".1234567"); n > 100 {
		t.Errorf("socket path %s is %d bytes with its temporary suffix, too close to the limit", sock, n)
	}
	var statErr error
	runner := func(ctx context.Context, args []string) error {
		_, statErr = os.Stat(sock)
		return nil
	}
	cmd := &TestLocksDirCmd{TestRunCmd: TestRunCmd{runner: runner}, locksDir: locksDir}
	if err := cli.Run(context.Background(), []cli.Command{Wrap(cmd)}, []string{"run"}); err != nil {
		t.Fatal(err)
	}
	if statErr != nil {
		t.Errorf("want the service lock socket in the derived locks dir: %v", statErr)
	}
}
