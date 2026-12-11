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

// TestLocksDirSamePath verifies that every spelling of a data directory's path
// gives the same locks dir, before and after the directory is created, and
// that different data directories get different ones.
func TestLocksDirSamePath(t *testing.T) {
	parent, err := os.MkdirTemp(testDir, "data")
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(parent, "data")

	before := LocksDirFor(data)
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
	}
	for _, spelling := range spellings {
		if got := LocksDirFor(spelling); got != before {
			t.Errorf("%s: got locks dir %s, want %s", spelling, got, before)
		}
	}

	if other := LocksDirFor(parent); other == before {
		t.Errorf("different data directories got the same locks dir %s", other)
	}
	if LocksDirFor("") != LocksDirFor(wd) {
		t.Error("an empty data directory must mean the working directory")
	}
}

// TestLocksDirFor verifies that a service using LocksDirFor creates the base
// dir and its locks dir and keeps its lock sockets there, and that the socket
// path is well within the platform limit.
func TestLocksDirFor(t *testing.T) {
	data, err := os.MkdirTemp(testDir, "data")
	if err != nil {
		t.Fatal(err)
	}
	locksDir := LocksDirFor(data)
	t.Cleanup(func() { os.RemoveAll(locksDir) })
	if filepath.Dir(locksDir) != locksBase() {
		t.Errorf("locks dir %s is not under the base %s", locksDir, locksBase())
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
