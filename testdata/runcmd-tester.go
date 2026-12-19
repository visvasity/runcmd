// Copyright (c) 2025 Visvasity LLC

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/visvasity/cli"
	"github.com/visvasity/runcmd"
)

func main() {
	cmds := []cli.Command{
		runcmd.Wrap(&ExampleRunCmd{}),
	}
	if err := cli.Run(context.Background(), cmds, os.Args); err != nil {
		os.Exit(1)
	}
}

// ExampleRunCmd is a sub-command that demonstrates how to use the
// background/self-monitor/restart features implemented by the runcmd package.
type ExampleRunCmd struct {
	// RunTime determines the amount of time to run.
	RunTime time.Duration

	// Fail makes the subcommand fail to initialize.
	Fail bool

	// FailWithReport when true the subcommand fail with an error reported back
	// to the parent if any; when false subcommand will die silently and parent
	// process if any shall notice (and may be restart) by other means.
	FailWithReport bool

	// RemoveBinaryInMonitor when true makes the background self-monitor process
	// delete its own executable, so that it fails to start the service child.
	RemoveBinaryInMonitor bool

	// SkipReport when true the subcommand never calls runcmd.Report, so runcmd
	// must report the run function's return value to the parent.
	SkipReport bool

	// ExitWithoutReport when true the subcommand exits the process with
	// os.Exit(0) at startup, so that no initialization status is reported.
	ExitWithoutReport bool

	// StopFile when non-empty names a file to which the subcommand appends a
	// line with its PID and the cause when its context is canceled, so that
	// tests can tell a graceful shutdown from a kill.
	StopFile string

	// LocksDirFlag names the locks dir; when empty, runcmd uses its default.
	LocksDirFlag string
	// LogsDirFlag names the directory of the log files.
	LogsDirFlag string

	tag string

	readyURL string
}

func (c *ExampleRunCmd) Purpose() string {
	return "Example program to demo using runcmd package"
}

func (c *ExampleRunCmd) Command() (string, *flag.FlagSet, cli.CmdFunc) {
	fset := new(flag.FlagSet)
	fset.DurationVar(&c.RunTime, "run-time", time.Millisecond, "Amount of time to run")
	fset.BoolVar(&c.Fail, "fail", false, "When true, subcommand is made to fail to start")
	fset.BoolVar(&c.FailWithReport, "fail-with-report", true, "When false, subcommand is made to die silently")
	fset.BoolVar(&c.RemoveBinaryInMonitor, "remove-binary-in-monitor", false, "When true, background monitor deletes its executable")
	fset.BoolVar(&c.SkipReport, "skip-report", false, "When true, successful startup is not reported explicitly")
	fset.BoolVar(&c.ExitWithoutReport, "exit-without-report", false, "When true, process exits at startup without reporting")
	fset.StringVar(&c.tag, "tag", "", "a tag for tests to identify processes from cmdline")
	fset.StringVar(&c.readyURL, "ready-url", "", "an URL to send startup signal for tests")
	fset.StringVar(&c.StopFile, "stop-file", "", "a file to record graceful shutdowns in, for tests")
	fset.StringVar(&c.LocksDirFlag, "locks-dir", "", "the locks dir, so that concurrent tests do not share one")
	fset.StringVar(&c.LogsDirFlag, "logs-dir", "", "the directory that the events of a Windows service name for its log files")
	return "run", fset, c.run
}

// LocksDir returns the -locks-dir flag, so that each test run uses its own
// locks dir; an empty one makes runcmd use its default.
func (c *ExampleRunCmd) LocksDir() string {
	return c.LocksDirFlag
}

// LogsDir returns the -logs-dir flag.
func (c *ExampleRunCmd) LogsDir() string {
	return c.LogsDirFlag
}

// Check runs in every process of the fork chain before any runcmd logic.
func (c *ExampleRunCmd) Check(ctx context.Context) error {
	if c.RemoveBinaryInMonitor {
		// The background self-monitor is the only process with the background
		// flag disabled, but not the self-monitor flag.
		if os.Getenv("RUNCMD_DISABLE_BACKGROUND_FLAG") != "" && os.Getenv("RUNCMD_DISABLE_SELFMONITOR_FLAG") == "" {
			binPath, err := os.Executable()
			if err != nil {
				return err
			}
			if err := os.Remove(binPath); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *ExampleRunCmd) run(ctx context.Context, args []string) error {
	if len(c.readyURL) != 0 {
		http.Get(c.readyURL)
	}

	if c.ExitWithoutReport {
		os.Exit(0)
	}

	if c.Fail {
		errFail := errors.New("FAILED")
		if c.FailWithReport {
			// Fail, but report failure to the parent.
			runcmd.Report(ctx, errFail)
			return errFail
		}
		// Fail silently without reporting to the parent.
		return errFail
	}
	if !c.SkipReport {
		runcmd.Report(ctx, nil) // Report successful startup.
	}

	select {
	case <-ctx.Done():
		if len(c.StopFile) != 0 {
			recordStop(c.StopFile, context.Cause(ctx))
		}
		return context.Cause(ctx)
	case <-time.After(c.RunTime):
		return nil
	}
}

// recordStop appends a line with the PID and the shutdown cause to path.
func recordStop(path string, cause error) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintf(os.Stderr, "could not open the stop file: %v\n", err)
		return
	}
	defer f.Close()
	if _, err := fmt.Fprintf(f, "%d %v\n", os.Getpid(), cause); err != nil {
		fmt.Fprintf(os.Stderr, "could not write the stop file: %v\n", err)
	}
}
