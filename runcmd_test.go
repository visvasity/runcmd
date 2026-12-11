// Copyright (c) 2025 Visvasity LLC

package runcmd

import (
	"context"
	"errors"
	"flag"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/visvasity/cli"
	"github.com/visvasity/runcmd/unixlock"
)

type TestRunCmd struct {
	runner cli.CmdFunc
}

func (c *TestRunCmd) Command() (string, *flag.FlagSet, cli.CmdFunc) {
	fset := new(flag.FlagSet)
	return "run", fset, c.runner
}

func TestBasicGoodRun(t *testing.T) {
	ctx := context.Background()
	count := 0
	runner := func(ctx context.Context, args []string) error {
		count++
		return nil
	}
	cmds := []cli.Command{
		Wrap(&TestRunCmd{runner: runner}),
	}
	if err := cli.Run(ctx, cmds, []string{"run"}); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("want count=1, got %d", count)
	}
}

func TestNoGoroutineLeak(t *testing.T) {
	ctx := context.Background()
	runner := func(ctx context.Context, args []string) error {
		return nil
	}
	cmds := []cli.Command{
		Wrap(&TestRunCmd{runner: runner}),
	}

	// First run starts the process-wide os/signal watcher goroutine, which never
	// exits, so it is excluded from the baseline.
	if err := cli.Run(ctx, cmds, []string{"run"}); err != nil {
		t.Fatal(err)
	}

	before := runtime.NumGoroutine()
	for range 10 {
		if err := cli.Run(ctx, cmds, []string{"run"}); err != nil {
			t.Fatal(err)
		}
	}
	// Goroutines may take a moment to exit after they are signaled.
	for i := 0; runtime.NumGoroutine() > before; i++ {
		if i == 100 {
			t.Fatalf("want at most %d goroutines, got %d", before, runtime.NumGoroutine())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type TestLocksDirCmd struct {
	TestRunCmd
	locksDir string
}

func (c *TestLocksDirCmd) LocksDir() string {
	return c.locksDir
}

func TestLockSocketNames(t *testing.T) {
	ctx := context.Background()

	// Use a short dir because macOS limits socket paths to 104 bytes.
	locksDir, err := os.MkdirTemp("", "runcmd")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(locksDir)

	program := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	tests := []struct {
		cmd      cli.Command
		wantSock string
	}{
		// Default (shared) locks dir uses program name prefix.
		{&TestRunCmd{}, filepath.Join(locksBase(), program+"-service.sock")},
		// Command specific locks dir uses plain names.
		{&TestLocksDirCmd{locksDir: locksDir}, filepath.Join(locksDir, "service.sock")},
	}
	for _, test := range tests {
		var statErr error
		runner := func(ctx context.Context, args []string) error {
			_, statErr = os.Stat(test.wantSock)
			return nil
		}
		switch c := test.cmd.(type) {
		case *TestRunCmd:
			c.runner = runner
		case *TestLocksDirCmd:
			c.runner = runner
		}
		if err := cli.Run(ctx, []cli.Command{Wrap(test.cmd)}, []string{"run"}); err != nil {
			t.Fatal(err)
		}
		if statErr != nil {
			t.Errorf("want service lock socket %s: %v", test.wantSock, statErr)
		}
	}
}

func TestBasicBadRun(t *testing.T) {
	ctx := context.Background()
	count := 0
	errBad := errors.New("BAD")
	runner := func(ctx context.Context, args []string) error {
		count++
		return errBad
	}
	cmds := []cli.Command{
		Wrap(&TestRunCmd{runner: runner}),
	}
	if err := cli.Run(ctx, cmds, []string{"run"}); !errors.Is(err, errBad) {
		t.Fatalf("want %v, got %v", errBad, err)
	}
	if count != 1 {
		t.Fatalf("want count=1, got %d", count)
	}
}

func TestSingleServiceInstance(t *testing.T) {
	var wg sync.WaitGroup
	defer wg.Wait()

	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(os.ErrClosed)

	var count atomic.Int32
	runner := func(ctx context.Context, args []string) error {
		count.Add(1)
		<-ctx.Done()
		return context.Cause(ctx)
	}
	cmds1 := []cli.Command{
		Wrap(&TestRunCmd{runner: runner}),
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := cli.Run(ctx, cmds1, []string{"run"}); err != nil {
			if !errors.Is(err, os.ErrClosed) {
				t.Error(err)
			}
		}
	}()

	// Wait for the go routine to begin running.
	waitFor(t, "the first service to start", func() bool { return count.Load() != 0 })

	cmds2 := []cli.Command{
		Wrap(&TestRunCmd{runner: runner}),
	}
	if err := cli.Run(ctx, cmds2, []string{"run"}); err == nil {
		t.Fatal("wanted non-nil error")
	}
	if count.Load() != 1 {
		t.Fatalf("want count=1, got %d", count.Load())
	}
}

func TestForegroundRestart(t *testing.T) {
	var wg sync.WaitGroup
	defer wg.Wait()

	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(os.ErrClosed)

	var count atomic.Int32
	runner := func(ctx context.Context, args []string) error {
		count.Add(1)
		<-ctx.Done()
		return context.Cause(ctx)
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		cmds1 := []cli.Command{
			Wrap(&TestRunCmd{runner: runner}),
		}
		if err := cli.Run(ctx, cmds1, []string{"run"}); err == nil {
			t.Errorf("want non-nil error for the --restart flag")
		}
	}()

	// Wait for the go routine to begin running.
	waitFor(t, "the first service to start", func() bool { return count.Load() != 0 })

	wg.Add(1)
	go func() {
		defer wg.Done()
		cmds2 := []cli.Command{
			Wrap(&TestRunCmd{runner: runner}),
		}
		if err := cli.Run(ctx, cmds2, []string{"run", "--restart"}); err != nil {
			if !errors.Is(err, os.ErrClosed) {
				t.Error(err)
			}
		}
	}()

	waitFor(t, "the second service to start", func() bool { return count.Load() == 2 })
}

// TestStop verifies that -stop shuts down a running service through its lock,
// so that the service sees a shutdown, and returns success.
func TestStop(t *testing.T) {
	var wg sync.WaitGroup
	defer wg.Wait()

	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(os.ErrClosed)

	var started atomic.Bool
	runner := func(ctx context.Context, args []string) error {
		started.Store(true)
		<-ctx.Done()
		return context.Cause(ctx)
	}

	runErr := make(chan error, 1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		runErr <- cli.Run(ctx, []cli.Command{Wrap(&TestRunCmd{runner: runner})}, []string{"run"})
	}()
	waitFor(t, "the service to start", started.Load)

	if err := cli.Run(ctx, []cli.Command{Wrap(&TestRunCmd{runner: runner})}, []string{"run", "--stop"}); err != nil {
		t.Fatalf("stop failed: %v", err)
	}
	if err := <-runErr; !errors.Is(err, unixlock.ErrShutdown) {
		t.Fatalf("want the service to see %v, got %v", unixlock.ErrShutdown, err)
	}
}

// TestStopNotRunning verifies that -stop succeeds when no service runs.
func TestStopNotRunning(t *testing.T) {
	runner := func(ctx context.Context, args []string) error {
		t.Error("-stop must not run the service")
		return nil
	}
	cmds := []cli.Command{Wrap(&TestRunCmd{runner: runner})}
	if err := cli.Run(context.Background(), cmds, []string{"run", "--stop"}); err != nil {
		t.Fatalf("want success, got %v", err)
	}
}

// TestStopFlagConflicts verifies that -stop is rejected with the flags that
// start a service.
func TestStopFlagConflicts(t *testing.T) {
	runner := func(ctx context.Context, args []string) error {
		t.Error("-stop must not run the service")
		return nil
	}
	for _, flag := range []string{"--background", "--self-monitor", "--restart"} {
		cmds := []cli.Command{Wrap(&TestRunCmd{runner: runner})}
		if err := cli.Run(context.Background(), cmds, []string{"run", "--stop", flag}); err == nil {
			t.Errorf("want an error for --stop with %s", flag)
		}
	}
}

// waitFor waits until cond holds, and fails the test if it does not within a
// minute, so that a service that never starts fails the test instead of
// hanging it until go test's timeout.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// TestUnreachableLockSocket verifies that a lock socket the user cannot connect
// to, like one that another user left behind in a shared locks dir, fails with
// an error that names the socket, instead of claiming that another instance
// runs.
func TestUnreachableLockSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("socket file permissions do not apply on windows")
	}
	if os.Getuid() == 0 {
		t.Skip("root can connect to any socket")
	}

	program := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	for _, name := range []string{"monitor.sock", "service.sock"} {
		if err := os.MkdirAll(locksBase(), 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(locksBase(), program+"-"+name)
		// Earlier tests leave their lock sockets behind, as runcmd does.
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		l.SetUnlinkOnClose(false)
		l.Close()
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}

		runner := func(ctx context.Context, args []string) error {
			t.Errorf("%s: the service must not run", name)
			return nil
		}
		err = cli.Run(context.Background(), []cli.Command{Wrap(&TestRunCmd{runner: runner})}, []string{"run"})
		if err == nil || !strings.Contains(err.Error(), "could not check") || !strings.Contains(err.Error(), path) {
			t.Errorf("%s: want an error naming the socket, got %v", name, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}
