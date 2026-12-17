// Copyright (c) 2026 Visvasity LLC

//go:build !windows

package runcmd

import (
	"context"
	"flag"
)

// setServiceFlags adds no flags: systemd and launchd run a service as an
// ordinary foreground process, which has nothing to answer.
func (v *RunCmd) setServiceFlags(fset *flag.FlagSet) {}

// runManaged returns false, for the same reason.
func (v *RunCmd) runManaged(ctx context.Context, args []string) (bool, error) {
	return false, nil
}
