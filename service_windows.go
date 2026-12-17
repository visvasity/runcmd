// Copyright (c) 2026 Visvasity LLC

package runcmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"sync"

	"golang.org/x/sys/windows/svc"
)

// errManagerStop is the cancellation cause of a service that the Service
// Control Manager asked to stop.
var errManagerStop = errors.New("the Service Control Manager asked the service to stop")

// setServiceFlags adds the flag that makes the run command a Windows service.
func (v *RunCmd) setServiceFlags(fset *flag.FlagSet) {
	fset.BoolVar(&v.WindowsService, "windows-service", v.WindowsService, "When true, runs as a Windows service. The Service Control Manager must have started the process.")
}

// runManaged runs the command as a Windows service when -windows-service is
// set, and returns true with the command's status. It returns false otherwise.
//
// The manager is told that the service runs when the command reports a
// successful initialization (see Report), and that it has stopped when the
// command returns.
func (v *RunCmd) runManaged(ctx context.Context, args []string) (bool, error) {
	if !v.WindowsService {
		return false, nil
	}
	// The manager keeps the service in the background, and would take the exit
	// of a -background launcher or of -stop for the end of the service.
	if v.Background || v.SelfMonitor || v.Stop {
		slog.Error("service: -windows-service cannot be combined with -background, -self-monitor or -stop", "background", v.Background, "self-monitor", v.SelfMonitor, "stop", v.Stop)
		return true, fmt.Errorf("-windows-service cannot be combined with -background, -self-monitor or -stop")
	}
	isService, err := svc.IsWindowsService()
	if err != nil {
		slog.Error("could not tell whether the Service Control Manager started the process", "err", err)
		return true, fmt.Errorf("could not tell whether the Service Control Manager started the process: %w", err)
	}
	if !isService {
		slog.Error("service: -windows-service is set, but the Service Control Manager did not start the process")
		return true, fmt.Errorf("-windows-service is set, but the Service Control Manager did not start the process")
	}

	s := &managedService{
		ctx:     ctx,
		started: make(chan struct{}),
		run:     func(ctx context.Context) error { return v.runUnmanaged(ctx, args) },
	}
	v.managerReport = s.report
	// The name is ignored for a service that runs in its own process.
	if err := svc.Run("", s); err != nil {
		slog.Error("could not run under the Service Control Manager", "err", err)
		return true, fmt.Errorf("could not run under the Service Control Manager: %w", err)
	}
	return true, s.err
}

// managedService answers the Service Control Manager for a command.
type managedService struct {
	ctx context.Context
	run func(context.Context) error

	// started is closed by the first report of a successful initialization.
	started chan struct{}
	once    sync.Once

	// err is what the command returned, or nil for a stop that the manager
	// asked for.
	err error
}

// report receives the initialization status of the command.
func (s *managedService) report(status error) {
	if status == nil {
		s.once.Do(func() { close(s.started) })
	}
}

// Execute runs the command until it returns, and asks it to stop when the
// manager says so. A failed command ends the service with the
// service-specific exit code 1, which `sc.exe query` shows.
//
// The service is in the start-pending state, in which the manager sends it no
// stop requests, until the command reports a successful initialization.
func (s *managedService) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	const accepts = svc.AcceptStop | svc.AcceptShutdown

	status <- svc.Status{State: svc.StartPending}

	ctx, cancel := context.WithCancelCause(s.ctx)
	defer cancel(nil)

	done := make(chan error, 1)
	go func() { done <- s.run(ctx) }()

	started, stopping := s.started, false
	for {
		select {
		case <-started:
			started = nil
			status <- svc.Status{State: svc.Running, Accepts: accepts}

		case err := <-done:
			if stopping && (errors.Is(err, errManagerStop) || errors.Is(err, context.Canceled)) {
				err = nil
			}
			if s.err = err; err != nil {
				slog.Error("service: the command has failed", "err", err)
				return true, 1
			}
			return false, 0

		case req := <-requests:
			switch req.Cmd {
			case svc.Interrogate:
				status <- req.CurrentStatus
			case svc.Stop, svc.Shutdown:
				slog.Info("service: the Service Control Manager asked the service to stop", "request", req.Cmd)
				stopping = true
				status <- svc.Status{State: svc.StopPending}
				cancel(errManagerStop)
			default:
				slog.Warn("service: ignoring an unexpected request of the Service Control Manager", "request", req.Cmd)
			}
		}
	}
}
