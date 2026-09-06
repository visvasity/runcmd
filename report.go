// Copyright (c) 2025 Visvasity LLC

package runcmd

import "context"

type runcmdContextKey int

var runcmdContextValue runcmdContextKey

func withRunCmd(ctx context.Context, rflags *RunCmd) context.Context {
	return context.WithValue(ctx, runcmdContextValue, rflags)
}

func fromContext(ctx context.Context) (*RunCmd, bool) {
	v, ok := ctx.Value(runcmdContextValue).(*RunCmd)
	return v, ok
}

// Report function sends success or failure status to the runcmd wrapper, if
// any, so that foreground and/or monitoring process is notified of success or
// failure of child process initialization.
func Report(ctx context.Context, status error) {
	if r, ok := fromContext(ctx); ok && r.reportf != nil {
		r.reportf(status)
	}
}
