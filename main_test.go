// Copyright (c) 2026 Visvasity LLC

package runcmd

import (
	"fmt"
	"os"
	"runtime"
	"testing"
)

// testDir is a private directory for one run of the tests. It is the default
// locks dir (os.TempDir) of every test and every tester process, and it holds
// every tester binary, so that sockets left by another user's or another
// concurrent run cannot block the tests, and the tests find and kill only
// their own processes.
var testDir string

func TestMain(m *testing.M) {
	// macOS limits socket paths to 104 bytes, and its per-user TMPDIR is long,
	// so the directory goes under /tmp there; its unique name and mode 0700
	// keep it private.
	base := ""
	if runtime.GOOS == "darwin" {
		base = "/tmp"
	}
	dir, err := os.MkdirTemp(base, "rc")
	if err != nil {
		fmt.Fprintf(os.Stderr, "could not create the test directory: %v\n", err)
		os.Exit(1)
	}
	testDir = dir

	// The in-process tests keep their default locks in this directory too; the
	// tester processes get it through their --locks-dir flag.
	useLocksBaseRoot(dir)

	// os.TempDir uses TMPDIR on unix and TMP or TEMP on windows; the tester
	// processes inherit them.
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		if err := os.Setenv(name, dir); err != nil {
			fmt.Fprintf(os.Stderr, "could not set %s: %v\n", name, err)
			os.Exit(1)
		}
	}

	code := m.Run()
	if err := os.RemoveAll(dir); err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not remove the test directory: %v\n", err)
	}
	os.Exit(code)
}
