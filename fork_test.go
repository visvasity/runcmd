// Copyright (c) 2025 Visvasity LLC

package runcmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// testerBuild builds the tester once per test run, into testDir, so that its
// path in the command line marks the processes of this run (see findProcesses).
var testerBuild = sync.OnceValues(func() (string, error) {
	binPath := filepath.Join(testDir, "runcmd-tester"+exeSuffix)
	build := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"+exeSuffix), "build", "-o", binPath, "testdata/runcmd-tester.go")
	if out, err := build.CombinedOutput(); err != nil {
		return "", fmt.Errorf("%w\n%s", err, out)
	}
	return binPath, nil
})

// makeCommand returns a command that runs the tester with args.
func makeCommand(t *testing.T, args ...string) *exec.Cmd {
	binPath, err := testerBuild()
	if err != nil {
		t.Fatalf("could not build the tester: %v", err)
	}
	return exec.Command(binPath, args...)
}

func TestForkCommand(t *testing.T) {
	cmd := makeCommand(t, "--run-time", "1s", "--tag=TestForkCommand")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()

	t.Log(findProcesses(t, "tag=TestForkCommand"))
}

// TestSelfMonitorStartFailure verifies that when the background self-monitor
// fails to start its first service child, the failure (not success) is
// reported to the foreground launcher.
func TestSelfMonitorStartFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a running executable cannot be removed on windows")
	}

	dir, binPath := buildTester(t)

	tag := "tag=TestSelfMonitorStartFailure"
	defer func() {
		pids, _ := findProcesses(t, tag)
		killProcesses(t, pids...)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	runErr := runTester(ctx, t, dir, binPath, nil, "run", "--background", "--self-monitor", "--remove-binary-in-monitor", "--run-time=10m", "--"+tag)

	if _, err := os.Stat(binPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("background monitor did not remove the tester binary: %v", err)
	}
	if ctx.Err() != nil {
		t.Fatalf("foreground did not finish: %v", context.Cause(ctx))
	}
	if runErr == nil {
		t.Fatal("foreground reported success although the monitor could not start the service")
	}
}

// TestBackgroundFallbackReport verifies that when the run function returns nil
// without calling runcmd.Report, runcmd reports that success to the foreground
// launcher on its behalf.
func TestBackgroundFallbackReport(t *testing.T) {
	dir, binPath := buildTester(t)

	tag := "tag=TestBackgroundFallbackReport"
	defer func() {
		pids, _ := findProcesses(t, tag)
		killProcesses(t, pids...)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	runErr := runTester(ctx, t, dir, binPath, nil, "run", "--background", "--skip-report", "--run-time=100ms", "--"+tag)

	if ctx.Err() != nil {
		t.Fatalf("foreground did not finish: %v", context.Cause(ctx))
	}
	if runErr != nil {
		t.Fatalf("foreground reported failure although the service ran successfully: %v", runErr)
	}
}

// TestExitWithoutReport verifies that the foreground launcher and the
// self-monitor recognize a child that died without reporting its initialization
// status, and fail instead of waiting or claiming success.
func TestExitWithoutReport(t *testing.T) {
	dir, binPath := buildTester(t)

	tag := "tag=TestExitWithoutReport"
	defer func() {
		pids, _ := findProcesses(t, tag)
		killProcesses(t, pids...)
	}()

	tests := []struct {
		flag    string
		wantLog string
	}{
		{"--background", "foreground: background process died without reporting its initialization status"},
		{"--self-monitor", "monitor: child process died without reporting its initialization status"},
	}
	for _, test := range tests {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		var stderr bytes.Buffer
		runErr := runTester(ctx, t, dir, binPath, &stderr, "run", test.flag, "--exit-without-report", "--"+tag)
		if ctx.Err() != nil {
			t.Fatalf("%s: foreground did not finish: %v", test.flag, context.Cause(ctx))
		}
		if runErr == nil {
			t.Errorf("%s: foreground reported success although the child died without a report", test.flag)
		}
		if !strings.Contains(stderr.String(), test.wantLog) {
			t.Errorf("%s: want log message %q", test.flag, test.wantLog)
		}
	}
}

// TestSelfMonitorGracefulRestart verifies that restarting a self-monitored
// background service asks the old service child to shut down, so that it runs
// its shutdown path, instead of killing it.
func TestSelfMonitorGracefulRestart(t *testing.T) {
	dir, binPath := buildTester(t)
	stopFile := filepath.Join(dir, "stops.txt")

	tag := "tag=TestSelfMonitorGracefulRestart"
	defer func() {
		pids, _ := findProcesses(t, tag)
		killProcesses(t, pids...)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	args := []string{"run", "--background", "--self-monitor", "--run-time=10m", "--stop-file=" + stopFile, "--" + tag}
	if err := runTester(ctx, t, dir, binPath, nil, args...); err != nil {
		t.Fatalf("could not start the first self-monitored service: %v", err)
	}
	restartArgs := append([]string{"run", "--restart"}, args[1:]...)
	if err := runTester(ctx, t, dir, binPath, nil, restartArgs...); err != nil {
		t.Fatalf("could not restart the self-monitored service: %v", err)
	}

	data, err := os.ReadFile(stopFile)
	if err != nil {
		t.Fatalf("the old service child did not record a graceful shutdown: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 1 || !strings.HasSuffix(lines[0], " shutdown") {
		t.Fatalf("want one graceful shutdown in the stop file, got %q", data)
	}
}

// TestStopBackground verifies that -stop shuts down a background service, with
// and without a self-monitor, through its shutdown path, and that no process of
// it remains.
func TestStopBackground(t *testing.T) {
	dir, binPath := buildTester(t)

	tag := "tag=TestStopBackground"
	defer func() {
		pids, _ := findProcesses(t, tag)
		killProcesses(t, pids...)
	}()

	for _, flags := range [][]string{{"--background"}, {"--background", "--self-monitor"}} {
		stopFile := filepath.Join(dir, fmt.Sprintf("stops-%d.txt", len(flags)))
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		args := append([]string{"run"}, flags...)
		args = append(args, "--run-time=10m", "--stop-file="+stopFile, "--"+tag)
		if err := runTester(ctx, t, dir, binPath, nil, args...); err != nil {
			t.Fatalf("%v: could not start the service: %v", flags, err)
		}
		if err := runTester(ctx, t, dir, binPath, nil, "run", "--stop", "--"+tag); err != nil {
			t.Fatalf("%v: could not stop the service: %v", flags, err)
		}

		data, err := os.ReadFile(stopFile)
		if err != nil {
			t.Fatalf("%v: the service did not record a graceful shutdown: %v", flags, err)
		}
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		if len(lines) != 1 || !strings.HasSuffix(lines[0], " shutdown") {
			t.Fatalf("%v: want one graceful shutdown in the stop file, got %q", flags, data)
		}

		// The locks are free once -stop returns, but the processes may take a
		// moment longer to exit.
		for {
			pids, err := findProcesses(t, tag)
			if err != nil {
				t.Fatal(err)
			}
			if len(pids) == 0 {
				break
			}
			if ctx.Err() != nil {
				t.Fatalf("%v: processes %v remain after -stop", flags, pids)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}

// buildTester compiles the tester into a short, private temporary directory,
// which also serves as the locks dir, so that the test doesn't interfere with
// other runcmd-tester instances. It returns the directory and the binary path.
func buildTester(t *testing.T) (string, string) {
	dir, err := os.MkdirTemp("", "runcmd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	binPath := filepath.Join(dir, "runcmd-tester"+exeSuffix)
	build := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"+exeSuffix), "build", "-o", binPath, "testdata/runcmd-tester.go")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("could not build the tester: %v\n%s", err, out)
	}
	return dir, binPath
}

// runTester runs the tester binary in the foreground with dir as the locks
// dir, logs its stderr (also saved into stderr, if non-nil), and returns its
// exit status.
func runTester(ctx context.Context, t *testing.T, dir, binPath string, stderr *bytes.Buffer, args ...string) error {
	if stderr == nil {
		stderr = new(bytes.Buffer)
	}
	cmd := exec.CommandContext(ctx, binPath, args...)
	// os.TempDir uses TMPDIR on unix and TMP or TEMP on windows.
	cmd.Env = append(os.Environ(), "TMPDIR="+dir, "TMP="+dir, "TEMP="+dir, "RUNCMD_DISABLE_BACKGROUND_FLAG=", "RUNCMD_DISABLE_SELFMONITOR_FLAG=")
	cmd.Stderr = stderr
	err := cmd.Run()
	t.Logf("foreground stderr:\n%s", stderr.Bytes())
	return err
}

type ForkTest struct {
	wg sync.WaitGroup
}

func (v *ForkTest) Close() {
	v.wg.Wait()
}

func (v *ForkTest) kill(ctx context.Context, t *testing.T, pattern string) error {
	if len(pattern) == 0 {
		pattern = testerPattern
	}
	pids, err := findProcesses(t, pattern)
	if err != nil {
		return err
	}
	if err := killProcesses(t, pids...); err != nil {
		return err
	}
	return nil
}

type ForkTestItem struct {
	Tag string

	CmdArgs []string

	owner *ForkTest

	server *httptest.Server
	ready  atomic.Bool

	ctx    context.Context
	cancel context.CancelCauseFunc

	stdout bytes.Buffer
	stderr bytes.Buffer
}

func (v *ForkTest) startTestCmd(ctx context.Context, t *testing.T, tag string, args ...string) (*ForkTestItem, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	x := &ForkTestItem{
		CmdArgs: args,
		Tag:     tag,
		ctx:     ctx,
		cancel:  cancel,
		owner:   v,
	}
	x.server = httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		x.ready.Store(true)
	}))

	cmd := makeCommand(t, args...)
	cmd.Args = append(cmd.Args, "--run-time=10m")
	cmd.Args = append(cmd.Args, fmt.Sprintf("--tag=%s", tag))
	cmd.Args = append(cmd.Args, fmt.Sprintf("--ready-url=%s/", x.server.URL))
	//cmd.Stdout, cmd.Stderr = &x.stdout, &x.stderr
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Error(err)
		return nil, err
	}
	v.wg.Add(1)
	go func() {
		cmd.Wait()
		t.Logf("tag=%s %v has died (stdout=%s stderr=%s)", tag, args, bytes.TrimSpace(x.stdout.Bytes()), bytes.TrimSpace(x.stderr.Bytes()))
		x.cancel(os.ErrClosed)
		v.wg.Done()
	}()
	return x, nil
}

func (v *ForkTestItem) Close() {
	<-v.ctx.Done()
	v.server.Close()
}

func (v *ForkTestItem) waitForReady(ctx context.Context, t *testing.T) error {
	cmdCtxCh := v.ctx.Done()
	if hasBackgroundFlag(v.CmdArgs) {
		cmdCtxCh = nil
	}

	for {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-cmdCtxCh:
			return context.Cause(v.ctx)
		case <-time.After(time.Millisecond):
			if v.ready.Load() {
				return nil
			}
		}
	}
}

func (v *ForkTestItem) getPids(ctx context.Context, t *testing.T) ([]int, error) {
	pids, err := findProcesses(t, fmt.Sprintf("tag=%s", v.Tag))
	if err != nil {
		t.Error(err)
		return nil, err
	}
	if len(pids) != 0 {
		return pids, nil
	}
	return nil, nil
}

func (v *ForkTestItem) kill(ctx context.Context, t *testing.T) error {
	return v.owner.kill(ctx, t, fmt.Sprintf("tag=%s", v.Tag))
}

func (v *ForkTestItem) waitToDie(ctx context.Context, t *testing.T) error {
	pids, err := v.getPids(ctx, t)
	if err != nil {
		return err
	}

	cmdCtxCh := v.ctx.Done()
	if hasBackgroundFlag(v.CmdArgs) {
		cmdCtxCh = nil
	}

	logTicker := time.NewTicker(time.Second)
	defer logTicker.Stop()

	nlive := len(pids)
	for {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)

		case <-cmdCtxCh:
			err := context.Cause(v.ctx)
			if !errors.Is(err, os.ErrClosed) {
				return err
			}
			return nil

		case <-logTicker.C:
			log.Printf("waiting for %d out of pids %v to die from %v (tag=%s)", nlive, pids, v.CmdArgs, v.Tag)

		case <-time.After(time.Millisecond):
			list, err := findProcesses(t, fmt.Sprintf("tag=%s", v.Tag))
			if err != nil {
				t.Error(err)
				return err
			}
			nlive = 0
			for _, pid := range pids {
				if slices.Contains(list, pid) {
					nlive++
				}
			}
			if nlive == 0 {
				return nil
			}
		}
	}
}

var commands = [][]string{
	{"run"},
	{"run", "--restart"},
	{"run", "--background"},
	{"run", "--restart", "--background"},
	{"run", "--self-monitor"},
	{"run", "--restart", "--self-monitor"},
	{"run", "--background", "--self-monitor"},
	{"run", "--restart", "--background", "--self-monitor"},
}

func TestCommandMatrix(t *testing.T) {
	var ftest ForkTest
	defer ftest.Close()

	// Windows is several times slower: antivirus scans every new process, and
	// findProcesses queries are not cheap.
	timeout := 120 * time.Second
	if runtime.GOOS == "windows" {
		timeout = 9 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	if err := ftest.kill(ctx, t, ""); err != nil {
		t.Fatal(err)
	}

	test := func(firstArgs, secondArgs []string) error {
		first, err := ftest.startTestCmd(ctx, t, "TestCommandMatrix/first", firstArgs...)
		if err != nil {
			t.Error(err)
			return err
		}
		defer first.Close()

		if err := first.waitForReady(ctx, t); err != nil {
			t.Error(err)
			return err
		}

		firstPids, err := first.getPids(ctx, t)
		if err != nil {
			t.Error(err)
			return err
		}
		t.Logf("found pids %v for first command %q", firstPids, firstArgs)

		second, err := ftest.startTestCmd(ctx, t, "TestCommandMatrix/second", secondArgs...)
		if err != nil {
			t.Error(err)
			return err
		}
		defer second.Close()

		if hasRestartFlag(secondArgs) {
			// When there is a --restart flag, first command processes are expected to die.
			if err := first.waitToDie(ctx, t); err != nil {
				t.Error(err)
				return err
			}
			if err := second.waitForReady(ctx, t); err != nil {
				t.Error(err)
				return err
			}
			secondPids, err := second.getPids(ctx, t)
			if err != nil {
				t.Error(err)
				return err
			}
			if len(secondPids) == 0 {
				t.Errorf("wanted non-zero number of second command pids")
				return fmt.Errorf("no processes for the second command")
			}
			t.Logf("found pids %v for second command %q", secondPids, secondArgs)
			<-first.ctx.Done()
			if err := second.kill(ctx, t); err != nil {
				t.Error(err)
				return err
			}
			if err := second.waitToDie(ctx, t); err != nil {
				t.Error(err)
				return err
			}
			return nil
		}

		// Second command processes are expected to die cause there is no --restart flag.
		if err := second.waitToDie(ctx, t); err != nil {
			t.Error(err)
			return err
		}
		<-second.ctx.Done()
		if err := first.kill(ctx, t); err != nil {
			t.Error(err)
			return err
		}
		if err := first.waitToDie(ctx, t); err != nil {
			t.Error(err)
			return err
		}
		return nil
	}

	for i := range len(commands) {
		for j := range len(commands) {
			t.Logf("==>> %v vs %v", commands[i], commands[j])
			if err := test(commands[i], commands[j]); err != nil {
				t.Fatal(err)
			}
			ftest.wg.Wait()
		}
	}
}

func hasBackgroundFlag(args []string) bool {
	for _, arg := range args {
		if arg == "-background" || arg == "--background" || arg == "--background=true" {
			return true
		}
	}
	return false
}

func hasRestartFlag(args []string) bool {
	for _, arg := range args {
		if arg == "-restart" || arg == "--restart" || arg == "--restart=true" {
			return true
		}
	}
	return false
}
