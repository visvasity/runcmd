// Copyright (c) 2026 Visvasity LLC

package runcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/visvasity/cli"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// execution is one call of managedService.Execute, with the channels of the
// Service Control Manager.
type execution struct {
	requests chan svc.ChangeRequest
	status   chan svc.Status
	result   chan [2]uint32 // Whether the exit code is service-specific, and the exit code.
	service  *managedService
}

// execute calls Execute with run, and waits until the service reports that
// it is starting.
func execute(t *testing.T, run func(context.Context) error) *execution {
	t.Helper()
	e := &execution{
		requests: make(chan svc.ChangeRequest),
		status:   make(chan svc.Status),
		result:   make(chan [2]uint32, 1),
		service:  &managedService{ctx: t.Context(), run: run, started: make(chan struct{})},
	}
	go func() {
		specific, code := e.service.Execute(nil, e.requests, e.status)
		var s uint32
		if specific {
			s = 1
		}
		e.result <- [2]uint32{s, code}
	}()
	if got, want := e.nextStatus(t), (svc.Status{State: svc.StartPending}); got != want {
		t.Fatalf("the first status is %+v, want %+v", got, want)
	}
	return e
}

// start reports a successful initialization, and waits until the service
// reports that it runs.
func (e *execution) start(t *testing.T) {
	t.Helper()
	e.service.report(nil)
	want := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	if got := e.nextStatus(t); got != want {
		t.Fatalf("the status after a successful initialization is %+v, want %+v", got, want)
	}
}

func (e *execution) nextStatus(t *testing.T) svc.Status {
	t.Helper()
	select {
	case s := <-e.status:
		return s
	case <-time.After(10 * time.Second):
		t.Fatal("the service reported no status in 10 seconds")
		return svc.Status{}
	}
}

func (e *execution) send(t *testing.T, req svc.ChangeRequest) {
	t.Helper()
	select {
	case e.requests <- req:
	case <-time.After(10 * time.Second):
		t.Fatalf("the service did not take the request %+v in 10 seconds", req)
	}
}

// wantResult waits for Execute to return, and checks what it returned and the
// error that it kept.
func (e *execution) wantResult(t *testing.T, specific bool, code uint32, err error) {
	t.Helper()
	select {
	case got := <-e.result:
		if (got[0] == 1) != specific || got[1] != code {
			t.Errorf("Execute returned (%v, %d), want (%v, %d)", got[0] == 1, got[1], specific, code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Execute did not return in 10 seconds")
	}
	if e.service.err != err {
		t.Errorf("the service kept the error %v, want %v", e.service.err, err)
	}
}

// untilStopped waits to be asked to stop, and returns the reason.
func untilStopped(ctx context.Context) error {
	<-ctx.Done()
	return context.Cause(ctx)
}

func TestExecuteStops(t *testing.T) {
	for _, cmd := range []svc.Cmd{svc.Stop, svc.Shutdown} {
		e := execute(t, untilStopped)
		e.start(t)
		e.send(t, svc.ChangeRequest{Cmd: cmd})
		if got := e.nextStatus(t); got.State != svc.StopPending {
			t.Errorf("after the request %d, the status is %+v, want StopPending", cmd, got)
		}
		e.wantResult(t, false, 0, nil)
	}
}

func TestExecuteReportsOnce(t *testing.T) {
	e := execute(t, untilStopped)
	// A failed initialization does not start the service, and a repeated
	// report changes nothing.
	e.service.report(errors.New("not yet"))
	e.start(t)
	e.service.report(nil)

	current := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	e.send(t, svc.ChangeRequest{Cmd: svc.Interrogate, CurrentStatus: current})
	if got := e.nextStatus(t); got != current {
		t.Errorf("the answer to an interrogation is %+v, want %+v", got, current)
	}
	e.send(t, svc.ChangeRequest{Cmd: svc.Pause}) // Ignored.
	e.send(t, svc.ChangeRequest{Cmd: svc.Stop})
	if got := e.nextStatus(t); got.State != svc.StopPending {
		t.Errorf("the status is %+v, want StopPending", got)
	}
	e.wantResult(t, false, 0, nil)
}

func TestExecuteCommandReturns(t *testing.T) {
	e := execute(t, func(context.Context) error { return nil })
	e.wantResult(t, false, 0, nil)

	errFail := errors.New("the command failed")
	e = execute(t, func(context.Context) error { return errFail })
	e.wantResult(t, true, 1, errFail)
}

func TestExecuteStopFails(t *testing.T) {
	errCleanup := errors.New("the cleanup failed")
	e := execute(t, func(ctx context.Context) error {
		<-ctx.Done()
		return errCleanup
	})
	e.start(t)
	e.send(t, svc.ChangeRequest{Cmd: svc.Stop})
	e.nextStatus(t)
	e.wantResult(t, true, 1, errCleanup)
}

// waitForState waits until the service is in the state want, and returns its
// status.
func waitForState(t *testing.T, s *mgr.Service, want svc.State) svc.Status {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for {
		status, err := s.Query()
		if err != nil {
			t.Fatalf("could not query the service: %v", err)
		}
		if status.State == want {
			return status
		}
		if time.Now().After(deadline) {
			t.Fatalf("the service is in the state %d after a minute, want %d", status.State, want)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestServiceControlManager runs the tester as a real Windows service, which
// only an elevated administrator can create.
func TestServiceControlManager(t *testing.T) {
	m, err := mgr.Connect()
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Skipf("skipped: creating a service needs an elevated administrator: %v", err)
		}
		t.Fatalf("could not connect to the Service Control Manager: %v", err)
	}
	defer m.Disconnect()

	dir, binPath := buildTester(t)

	// create makes a service of the tester that is deleted with the test.
	create := func(t *testing.T, args ...string) *mgr.Service {
		name := fmt.Sprintf("runcmd-test-%d-%d", os.Getpid(), time.Now().UnixNano())
		args = append([]string{"run", "-windows-service", "--locks-dir=" + dir}, args...)
		s, err := m.CreateService(name, binPath, mgr.Config{StartType: mgr.StartManual}, args...)
		if err != nil {
			t.Fatalf("could not create the service %s: %v", name, err)
		}
		t.Cleanup(func() {
			if status, err := s.Query(); err != nil {
				t.Errorf("could not query the service %s: %v", name, err)
			} else if status.State != svc.Stopped {
				killProcesses(t, int(status.ProcessId))
			}
			if err := s.Delete(); err != nil {
				t.Errorf("could not delete the service %s: %v", name, err)
			}
			s.Close()
		})
		return s
	}

	t.Run("start and stop", func(t *testing.T) {
		stopFile := filepath.Join(dir, "stops")
		s := create(t, "--run-time=10m", "--stop-file="+stopFile)
		if err := s.Start(); err != nil {
			t.Fatalf("could not start the service: %v", err)
		}
		running := waitForState(t, s, svc.Running)
		if pids, err := findProcesses(t, testerPattern); err != nil || len(pids) != 1 || pids[0] != int(running.ProcessId) {
			t.Errorf("the tester processes are %v (%v), want only the service process %d", pids, err, running.ProcessId)
		}
		if _, err := s.Control(svc.Stop); err != nil {
			t.Fatalf("could not stop the service: %v", err)
		}
		stopped := waitForState(t, s, svc.Stopped)
		if stopped.Win32ExitCode != 0 {
			t.Errorf("the stopped service has the exit code %d, want 0", stopped.Win32ExitCode)
		}
		data, err := os.ReadFile(stopFile)
		if err != nil || !strings.Contains(string(data), errManagerStop.Error()) {
			t.Errorf("the stop file holds %q (%v), want a graceful stop with the cause %q", data, err, errManagerStop)
		}
	})

	t.Run("failure", func(t *testing.T) {
		s := create(t, "--fail")
		if err := s.Start(); err != nil {
			t.Fatalf("could not start the service: %v", err)
		}
		stopped := waitForState(t, s, svc.Stopped)
		if stopped.Win32ExitCode != uint32(windows.ERROR_SERVICE_SPECIFIC_ERROR) || stopped.ServiceSpecificExitCode != 1 {
			t.Errorf("the failed service has the exit codes %d and %d, want %d and 1", stopped.Win32ExitCode, stopped.ServiceSpecificExitCode, windows.ERROR_SERVICE_SPECIFIC_ERROR)
		}
	})
}

// TestWindowsServiceFlag checks the uses of -windows-service that fail before
// the Service Control Manager is reached.
func TestWindowsServiceFlag(t *testing.T) {
	tests := []struct {
		args []string
		want string // A part of the error.
	}{
		{[]string{"run", "-windows-service"}, "did not start the process"},
		{[]string{"run", "-windows-service", "-background"}, "cannot be combined"},
		{[]string{"run", "-windows-service", "-self-monitor"}, "cannot be combined"},
		{[]string{"run", "-windows-service", "-stop"}, "cannot be combined"},
	}
	for _, tt := range tests {
		ran := false
		runner := func(context.Context, []string) error {
			ran = true
			return nil
		}
		err := cli.Run(t.Context(), []cli.Command{Wrap(&TestRunCmd{runner: runner})}, tt.args)
		if err == nil || !strings.Contains(err.Error(), tt.want) || ran {
			t.Errorf("%v returned the error %v and ran the command: %v, want an error with %q and no run", tt.args, err, ran, tt.want)
		}
	}
}
