// Copyright (c) 2025 Visvasity LLC

package main

import (
	"context"
	"errors"
	"flag"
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

// ExampleRunCmd is a sub-command that uses demonstrates how to use the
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
	return "run", fset, c.run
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
		return context.Cause(ctx)
	case <-time.After(c.RunTime):
		return nil
	}
}
