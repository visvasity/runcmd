// Copyright (c) 2025 Visvasity LLC

// Package runcmd adds -background, -restart, -self-monitor and -stop flags to
// other cli.Command objects and turns them into daemonizable services.
//
// # How long a background service runs
//
// -background detaches the service from the terminal that started it: on
// Unix it runs in a new session, and on Windows without a console. It keeps
// running after that terminal or SSH connection closes. It is not a system
// service, though: whether it outlives the user's logout depends on the
// operating system and on how the user logged in.
//
//   - Linux: it survives logging out, unless systemd-logind is configured with
//     KillUserProcesses=yes, which ends it with the login session that started
//     it, desktop or SSH. That is systemd's own default, but Debian, Ubuntu and
//     Fedora ship KillUserProcesses=no. Lingering (loginctl enable-linger) does
//     not change this; it only keeps the user's systemd manager running.
//   - macOS: started over SSH, it survives disconnecting, since an SSH login is
//     a session of its own. Started from Terminal in the desktop session, it
//     ends when the user logs out of the desktop.
//   - Windows: started over SSH, it breaks away from the job object that ends
//     the SSH session's processes, and survives disconnecting. Started from a
//     desktop session, it ends when the user logs off, because Windows ends
//     every process of the session.
//
// A service that must keep running across logouts and reboots belongs under
// the system's service manager (systemd, launchd or the Windows Service
// Control Manager), which also restarts it. Such a service runs in the
// foreground, without -background or -self-monitor: the service manager would
// take the exit of a -background launcher for the end of the service.
//
// # Windows services
//
// A Windows service must answer the Service Control Manager, and the run
// command does so with the -windows-service flag, which only Windows has. The
// command line that the service is registered with names the flag; it cannot
// be combined with -background, -self-monitor or -stop, and it fails in a
// process that the manager did not start. The service is
// start-pending until the command calls Report with a nil status, running from
// then on, and stopped when the command returns; a command that returns an
// error ends the service with the service-specific exit code 1. A stop request
// of the manager, or the shutdown of the system, cancels the command's
// context.
//
// The manager sends no stop request to a start-pending service, so a command
// that never calls Report cannot be stopped through the manager.
//
// The service writes its start, its stop and its failure, with the error of
// the command, or with the stack of a panic in the goroutine that the command
// is called in, to the Application log of Windows, which the Event Viewer
// shows, under the name of the service. A command that implements
// `interface { LogsDir() string }` names the directory of its log files there,
// and each event then tells its reader where to find more. The service
// registers its name as an event source when it first starts, which needs the
// rights of an administrator, as the LocalSystem account has; the Event Viewer
// shows the events of an unregistered source with a note that their
// description is missing.
package runcmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"math/rand"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/visvasity/cli"
	"github.com/visvasity/runcmd/unixlock"
)

// PassthroughEnv names additional environment variables to forward to a
// background daemon, on top of the fixed minimal set (daemonEnv: PATH, USER and
// HOME on Unix; see detach_windows.go for Windows) and the RUNCMD_* control
// variables. A background daemon is otherwise started with a
// clean environment, so a program that needs more must append the names here
// before running — for example an X client adds "DISPLAY" and "XAUTHORITY" so
// the detached daemon can still reach the display server. A name whose variable
// is unset in the parent is skipped.
var PassthroughEnv []string

type RunCmd struct {
	// Restart (-restart) when true, sends shutdown request to service instance
	// if it is running.
	Restart bool
	// Background (-background) when true, runs the service in the background as
	// a daemon, detached from the terminal. Whether it outlives the user's
	// logout differs between operating systems; see the package documentation.
	Background bool
	// SelfMonitor (-self-monitor) when true, makes the service to restart
	// automatically after a crash.
	SelfMonitor bool
	// Stop (-stop) when true, asks the running service and its self-monitor, if
	// any, to shut down, waits until they have, and exits without starting a
	// new instance. It is the only graceful stop for a background service on
	// Windows, which has no console to receive an interrupt.
	Stop bool
	// StopTimeout (-stop-timeout) bounds how long -stop waits for the service
	// to shut down.
	StopTimeout time.Duration
	// WindowsService (-windows-service) when true, runs the service under the
	// Windows Service Control Manager, which must have started the process. The
	// flag exists only on Windows.
	WindowsService bool

	main cli.CmdFunc
	cmd  cli.Command

	// locksDir holds the lock files for the service.
	locksDir string

	// reportf is a helper function that sends init status to the monitor/daemon
	// process.
	reportf func(error)

	// managerReport, if set, sends init status to the system's service manager
	// that started the process.
	managerReport func(error)
}

func (v *RunCmd) setFlags(fset *flag.FlagSet) {
	fset.BoolVar(&v.Restart, "restart", v.Restart, "When true, shutdowns existing service.")
	fset.BoolVar(&v.Background, "background", v.Background, "When true, runs as a background daemon. It outlives the terminal; whether it outlives logging out depends on the OS.")
	fset.BoolVar(&v.SelfMonitor, "self-monitor", v.SelfMonitor, "When true, auto restarts background service.")
	fset.BoolVar(&v.Stop, "stop", v.Stop, "When true, stops the running service and exits.")
	fset.DurationVar(&v.StopTimeout, "stop-timeout", time.Minute, "How long -stop waits for the service to shut down.")
	v.setServiceFlags(fset)
}

// run runs the command, under the system's service manager when the flags say
// so.
func (v *RunCmd) run(ctx context.Context, args []string) error {
	if managed, err := v.runManaged(ctx, args); managed {
		return err
	}
	return v.runUnmanaged(ctx, args)
}

func (v *RunCmd) runUnmanaged(ctx context.Context, args []string) (status error) {
	if x, ok := v.cmd.(interface{ Check(context.Context) error }); ok {
		if err := x.Check(withRunCmd(ctx, v)); err != nil {
			return err
		}
	}

	log.SetFlags(log.Lshortfile | log.Lmicroseconds)

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	// Setup shutdown signal handlers with signal name in the context cause.
	signalCh := make(chan os.Signal, 1)
	signal.Notify(signalCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signalCh)

	// The signal handler goroutine must exit when run returns, so it also
	// watches ctx; signal.Stop doesn't close signalCh.
	signalDone := make(chan struct{})
	go func() {
		defer close(signalDone)
		select {
		case <-ctx.Done():
		case sig := <-signalCh:
			cancel(fmt.Errorf("received signal %s", sig))
		}
	}()
	defer func() {
		cancel(nil)
		<-signalDone
	}()

	binaryPath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("failed to lookup binary: %w", err)
	}

	// Without a command specific LocksDir, the locks live in the per-user base
	// dir, which all of the user's programs share, so their socket names are
	// prefixed with the program name to avoid conflicts. A command specific
	// LocksDir keeps the plain names.
	if v.locksDir == "" {
		if x, ok := v.cmd.(interface{ LocksDir() string }); ok {
			v.locksDir = x.LocksDir()
		}
	}
	prefix := ""
	if v.locksDir == "" {
		v.locksDir = locksBase()
		prefix = strings.TrimSuffix(filepath.Base(binaryPath), ".exe") + "-"
	}
	// The per-user base dir, which is the default locks dir and holds the locks
	// dirs of LocksDirFor, could have been created first by another user, as in
	// /tmp, to block or answer for this user's services; it must be private
	// before it is used.
	if base := locksBase(); v.locksDir == base || filepath.Dir(v.locksDir) == base {
		if err := ensureLocksBase(base); err != nil {
			slog.Error("could not use the locks base dir", "dir", base, "err", err)
			return err
		}
	}
	if _, err := os.Stat(v.locksDir); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("could not stat locks dir %q: %w", v.locksDir, err)
		}
		if err := os.MkdirAll(v.locksDir, os.FileMode(0700)); err != nil {
			return fmt.Errorf("could not create locks dir %q: %w", v.locksDir, err)
		}
	}
	if err := checkLocksDir(v.locksDir); err != nil {
		slog.Error("could not use the locks dir", "dir", v.locksDir, "err", err)
		return err
	}

	if v.Stop {
		if v.Background || v.SelfMonitor || v.Restart {
			slog.Error("stop: -stop cannot be combined with -background, -self-monitor or -restart", "background", v.Background, "self-monitor", v.SelfMonitor, "restart", v.Restart)
			return fmt.Errorf("-stop cannot be combined with -background, -self-monitor or -restart")
		}
		monitorLock := unixlock.New(filepath.Join(v.locksDir, prefix+"monitor.sock"))
		serviceLock := unixlock.New(filepath.Join(v.locksDir, prefix+"service.sock"))
		return v.stop(ctx, monitorLock, serviceLock)
	}

	backgroundSock := filepath.Join(v.locksDir, prefix+"daemon.sock")
	backgroundLock := unixlock.New(backgroundSock)
	if quit, status := v.handleBackgroundFlag(ctx, backgroundLock, binaryPath); quit {
		return status
	}

	// Initialization status is reported only to the direct parent process, which
	// at this point is the background launcher, if any. It is reassigned below
	// when the parent is the self-monitor.
	v.reportf = func(status error) {
		if v.Background {
			unixlock.Report(ctx, backgroundLock, status)
		}
		if v.managerReport != nil {
			v.managerReport(status)
		}
		v.reportf = nil
	}
	// Report the final status if it was never reported, e.g., when the run
	// function returns without calling runcmd.Report or runcmd fails before it.
	defer func() {
		if v.reportf != nil {
			v.reportf(status)
		}
	}()

	serviceSock := filepath.Join(v.locksDir, prefix+"service.sock")
	serviceLock := unixlock.New(serviceSock)

	monitorSock := filepath.Join(v.locksDir, prefix+"monitor.sock")
	monitorLock := unixlock.New(monitorSock)
	if quit, status := v.handleSelfMonitorFlag(ctx, monitorLock, serviceLock, binaryPath); quit {
		return status
	}
	if v.SelfMonitor {
		// This is the service child of a self-monitor.
		v.reportf = func(status error) {
			unixlock.Report(ctx, monitorLock, status)
			v.reportf = nil
		}
	}

	closef, owner, err := serviceLock.TryLock(ctx)
	if err != nil {
		if owner < 0 && !v.Restart {
			// Not even the owner is known, as with a socket that another user
			// left behind, which this user cannot connect to.
			slog.Error("service: could not determine whether another instance runs", "socket", serviceSock, "err", err)
			return fmt.Errorf("could not check the service lock %s: %w", serviceSock, err)
		}
		if !v.Restart {
			slog.Error("service: could not acquire service socket file and restart flag is false", "socket", serviceSock, "err", err)
			return fmt.Errorf("another instance of the service is running (restart flag is false): %w", err)
		}
		slog.Debug("service: acquiring service socket file with a shutdown message", "socket", serviceSock)
		closef, err = serviceLock.Lock(ctx, true /* force */)
		if err != nil {
			return fmt.Errorf("could not acquire service lock with shutdown message: %w", err)
		}
		slog.Info("service: acquired service socket file through a shutdown message", "socket", serviceSock)
	}
	defer closef()

	// Keep the outer ctx intact: the deferred report above must not use the
	// lock context, which is canceled (by closef) before it runs.
	lctx, err := unixlock.WithLock(ctx, serviceLock)
	if err != nil {
		return err
	}

	return v.main(withRunCmd(lctx, v), args)
}

func (v *RunCmd) handleBackgroundFlag(ctx context.Context, backgroundLock *unixlock.Mutex, binPath string) (quit bool, status error) {
	// If the process is started with -background flag, user wants the initial
	// process to (1) start/restart/self-monitor the service in the background
	// and (2) exit quickly with success or failure of the service startup.

	background := v.Background
	if len(os.Getenv("RUNCMD_DISABLE_BACKGROUND_FLAG")) != 0 {
		background = false
	}
	if !background {
		return false, nil
	}

	closef, err := backgroundLock.Lock(ctx, false /* shutdown */)
	if err != nil {
		return true, fmt.Errorf("could not acquire lock on the daemonize lock file: %w", err)
	}
	defer closef()

	slog.Info("foreground: daemonize lock file is acquired/created successfully", "socket", backgroundLock.SocketPath())

	// Disable the -background flag for the forked-child instance and all it's
	// descendants.
	os.Setenv("RUNCMD_DISABLE_BACKGROUND_FLAG", "1")

	file, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return true, fmt.Errorf("failed to open %s: %w", os.DevNull, err)
	}
	defer file.Close()

	ctx, cancel := context.WithCancelCause(ctx)
	defer func() { cancel(status) }()

	cmd := exec.Command(binPath, os.Args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = file, file, file
	cmd.Dir = "/"
	cmd.Env = nil
	for _, key := range daemonEnv {
		cmd.Env = append(cmd.Env, fmt.Sprintf("%s=%s", key, os.Getenv(key)))
	}
	cmd.Env = append(cmd.Env,
		fmt.Sprintf("RUNCMD_DISABLE_SELFMONITOR_FLAG=%s", os.Getenv("RUNCMD_DISABLE_SELFMONITOR_FLAG")),
		fmt.Sprintf("RUNCMD_DISABLE_BACKGROUND_FLAG=%s", os.Getenv("RUNCMD_DISABLE_BACKGROUND_FLAG")),
	)
	// Forward any caller-requested variables (PassthroughEnv), skipping those
	// unset in the parent and any that duplicate a variable already in the minimal
	// set above (or an earlier passthrough entry), so a background daemon that
	// needs more than the minimal environment (for example an X client) can still
	// get it without overriding runcmd's own variables.
	seen := make(map[string]bool, len(cmd.Env))
	for _, e := range cmd.Env {
		if k, _, ok := strings.Cut(e, "="); ok {
			seen[k] = true
		}
	}
	for _, key := range PassthroughEnv {
		if seen[key] {
			continue
		}
		if val := os.Getenv(key); val != "" {
			cmd.Env = append(cmd.Env, fmt.Sprintf("%s=%s", key, val))
			seen[key] = true
		}
	}
	// if v.LogToStderr {
	// 	cmd.Stderr = os.Stderr
	// }

	cmd, err = startDetached(cmd)
	if err != nil {
		slog.Error("foreground: could not start background process", "err", err)
		return true, err
	}
	slog.Info("foreground: started new background process", "pid", cmd.Process.Pid)

	waitDone := make(chan struct{})
	go func() {
		defer close(waitDone)
		childStatus := cmd.Wait()
		slog.Info("foreground: background process has died", "pid", cmd.Process.Pid, "status", childStatus)
		cancel(noReportError(childStatus))
	}()

	status = unixlock.WaitForReport(ctx, backgroundLock)
	switch {
	case status == nil:
		slog.Info("background process is initialized successfully", "pid", cmd.Process.Pid)
	case errors.Is(status, errNoReport):
		slog.Error("foreground: background process died without reporting its initialization status", "pid", cmd.Process.Pid, "status", status)
		// Background process is known to be dead only in this case; otherwise it
		// keeps running beyond the foreground process, so we must not wait.
		<-waitDone
	default:
		slog.Error("background process has failed to initialize", "pid", cmd.Process.Pid, "status", status)
	}

	return true, status // End of the foreground process.
}

func (v *RunCmd) handleSelfMonitorFlag(ctx context.Context, monitorLock, serviceLock *unixlock.Mutex, binPath string) (quit bool, status error) {
	selfMonitor := v.SelfMonitor
	if len(os.Getenv("RUNCMD_DISABLE_SELFMONITOR_FLAG")) != 0 {
		selfMonitor = false
	}

	// If there is another self-monitor instance running, we should not proceed
	// independently if we are or are-not self-monitoring. So a successful return
	// indicates either no-other self-monitor active or self-monitor is active
	// for overselves.

	// When current process has no -self-monitor flag and there is another
	// self-monitor instance running, we should stop the other instance based on
	// the restart flag. Otherwise, we may end up with racing against the other
	// monitor repeatedly fail trying to start a new service and filling up the
	// logs.

	if !selfMonitor && !v.Restart {
		// Ensure that no self-monitored instance is running.
		closef, owner, err := monitorLock.TryLock(ctx)
		if err == nil {
			closef()
			return false, nil
		}
		if owner < 0 {
			// Not even the owner is known, as with a socket that another user
			// left behind, which this user cannot connect to.
			slog.Error("monitor: could not determine whether another monitor runs", "socket", monitorLock.SocketPath(), "err", err)
			return true, fmt.Errorf("could not check the monitor lock %s: %w", monitorLock.SocketPath(), err)
		}
		if err := monitorLock.CheckAncestor(ctx); err != nil {
			slog.Info("monitor: another monitor is active and restart flag is false", "socket", monitorLock.SocketPath(), "err", err)
			return true, os.ErrExist
		}
		return false, nil // my ancestor has the lock
	}

	if !selfMonitor && v.Restart {
		// Check and stop self-monitor if any is already running.
		if closef, _, err := monitorLock.TryLock(ctx); err == nil {
			closef()
			return false, nil
		}
		if err := monitorLock.CheckAncestor(ctx); err != nil {
			closef, err := monitorLock.Lock(ctx, true /* shutdown */)
			if err != nil {
				slog.Warn("monitor: could not shutdown existing monitor", "socket", monitorLock.SocketPath(), "err", err)
				return true, err
			}
			closef()
		}
		return false, nil // my ancestor has the lock
	}

	if selfMonitor && !v.Restart {
		closef, _, err := monitorLock.TryLock(ctx)
		if err != nil {
			slog.Warn("monitor: could not acquire self-monitoring lock and restart flag is false", "err", err)
			return true, err
		}
		defer closef()
	}

	if selfMonitor && v.Restart {
		closef, err := monitorLock.Lock(ctx, true /* shutdown */)
		if err != nil {
			slog.Warn("monitor: could not acquire self-monitor lock with shutdown message", "err", err)
			return true, err
		}
		defer closef()
	}

	ctx, err := unixlock.WithLock(ctx, monitorLock)
	if err != nil {
		return true, err
	}

	// Disable -self-monitor flag for the forked children.
	os.Setenv("RUNCMD_DISABLE_SELFMONITOR_FLAG", "1")

	for i := 0; ctx.Err() == nil; i++ {
		slog.Info("monitor: starting a monitored child process", "instance", i)
		status := v.monitorChild(ctx, monitorLock, serviceLock, binPath, os.Args[1:])
		if status != nil {
			slog.Warn("monitor: monitored child process died", "instance", i, "status", status)
		}
		if status == nil {
			slog.Warn("monitor: monitored child process quit with success status", "instance", i)
		}

		if i == 0 {
			if status != nil {
				return true, status // First child failure is reported back to the user.
			}
		}

		time.Sleep(50*time.Millisecond + time.Duration(rand.Intn(100))*time.Millisecond)
	}
	return true, context.Cause(ctx)
}

// monitorChild forks a child process and waits for the process to die. Returns
// the initialization status of the child process.
//
// Child process is expected to report it's initialization status and still
// continue execution.
//
// If child process dies without reporting the initialization status, then it's
// exit status is used as the initialization status.
//
// Note that child process may die with unsuccessful exit status, but a
// successful initialization status, in which case, this method returns nil.
//
// When the monitor is stopped, it asks the child to shut down through the
// child's service lock, as -restart does, so that the child runs its graceful
// shutdown path; it kills the child only if that request cannot be sent or the
// child does not exit within childStopTimeout.
func (v *RunCmd) monitorChild(ctx context.Context, monitorLock, serviceLock *unixlock.Mutex, binPath string, args []string) (status error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer func() { cancel(status) }()

	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Cancel = func() error {
		sctx, scancel := context.WithTimeout(context.Background(), childShutdownRequestTimeout)
		defer scancel()
		if err := serviceLock.Shutdown(sctx, cmd.Process.Pid); err != nil {
			slog.Warn("monitor: could not ask the child process to shut down; killing it", "pid", cmd.Process.Pid, "err", err)
			return cmd.Process.Kill()
		}
		slog.Info("monitor: asked the child process to shut down", "pid", cmd.Process.Pid)
		return nil
	}
	cmd.WaitDelay = childStopTimeout
	if err := cmd.Start(); err != nil {
		if v.reportf != nil {
			v.reportf(err)
		}
		slog.Error("monitor: child process command has failed (will retry)", "err", err)
		return err
	}
	slog.Info("monitor: started new child process", "pid", cmd.Process.Pid)

	waitDone := make(chan struct{})
	go func() {
		defer close(waitDone)
		childStatus := cmd.Wait()
		slog.Info("monitor: child process has died", "pid", cmd.Process.Pid, "status", childStatus)
		cancel(noReportError(childStatus))
	}()

	status = unixlock.WaitForReport(ctx, monitorLock)
	if errors.Is(status, errNoReport) {
		slog.Error("monitor: child process died without reporting its initialization status", "pid", cmd.Process.Pid, "status", status)
	} else {
		slog.Info("monitor: received initialization-status report from child process", "pid", cmd.Process.Pid, "status", status)
	}

	// Only the first child's status is reported to the background launcher, if
	// any; v.reportf becomes nil after the first report.
	if v.reportf != nil {
		v.reportf(status)
	}

	<-ctx.Done()

	// When ctx is canceled by the parent (e.g., a shutdown request), the child
	// is killed through exec.CommandContext; wait until it's reaped so that it
	// is not orphaned or overlapped by the next child.
	<-waitDone

	return status
}

// stop asks the running self-monitor, if any, and the running service, if any,
// to shut down, and waits until both have released their locks. The
// self-monitor is stopped first, so that it does not restart the service; it
// stops its service child itself. Stopping a service that is not running
// succeeds.
func (v *RunCmd) stop(ctx context.Context, monitorLock, serviceLock *unixlock.Mutex) error {
	ctx, cancel := context.WithTimeoutCause(ctx, v.StopTimeout, fmt.Errorf("did not stop within %v (-stop-timeout)", v.StopTimeout))
	defer cancel()

	monitorRan, err := stopLockOwner(ctx, monitorLock, "self-monitor")
	if err != nil {
		return err
	}
	serviceRan, err := stopLockOwner(ctx, serviceLock, "service")
	if err != nil {
		return err
	}
	if !monitorRan && !serviceRan {
		slog.Info("stop: the service is not running", "socket", serviceLock.SocketPath())
	}
	return nil
}

// stopLockOwner asks the process holding lock, whose role is named by role, to
// shut down, and waits until it releases the lock. It returns false when no
// process holds the lock.
func stopLockOwner(ctx context.Context, lock *unixlock.Mutex, role string) (bool, error) {
	owner, err := lock.Owner(ctx)
	if err != nil {
		if unixlock.IsFree(err) {
			return false, nil
		}
		slog.Error("stop: could not determine the lock owner", "role", role, "socket", lock.SocketPath(), "err", err)
		return false, fmt.Errorf("could not determine the %s process: %w", role, err)
	}
	if err := lock.Shutdown(ctx, owner); err != nil {
		if unixlock.IsFree(err) {
			return true, nil // It exited meanwhile.
		}
		slog.Error("stop: could not ask the process to stop", "role", role, "pid", owner, "err", err)
		return true, fmt.Errorf("could not ask the %s process %d to stop: %w", role, owner, err)
	}
	slog.Info("stop: asked the process to stop", "role", role, "pid", owner)

	// While the owner closes its socket, a query can fail ambiguously; Windows
	// resets the connection, for example. Such errors are expected after the
	// shutdown request, so they are retried until the lock is free, another
	// process holds it, or the timeout ends the wait.
	var lastErr error
	for {
		pid, err := lock.Owner(ctx)
		switch {
		case err != nil && unixlock.IsFree(err):
			slog.Info("stop: the process has stopped", "role", role, "pid", owner)
			return true, nil
		case err != nil && ctx.Err() == nil:
			lastErr = err
		case err == nil && pid != owner:
			slog.Error("stop: another process took the lock after the process stopped", "role", role, "pid", owner, "new-pid", pid)
			return true, fmt.Errorf("the %s process %d stopped, but process %d has taken its place", role, owner, pid)
		case err == nil:
			lastErr = nil // The owner still runs.
		}
		select {
		case <-ctx.Done():
			slog.Error("stop: the process did not stop", "role", role, "pid", owner, "cause", context.Cause(ctx), "last-err", lastErr)
			if lastErr != nil {
				return true, fmt.Errorf("the %s process %d %w; last check failed with: %w", role, owner, context.Cause(ctx), lastErr)
			}
			return true, fmt.Errorf("the %s process %d %w", role, owner, context.Cause(ctx))
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// childStopTimeout bounds how long a stopping monitor waits for its child to
// shut down gracefully before killing it.
const childStopTimeout = 30 * time.Second

// childShutdownRequestTimeout bounds delivering the shutdown request to the
// child; the request is local and tiny, so this only guards a wedged child.
const childShutdownRequestTimeout = 5 * time.Second

// errNoReport indicates that a child process died before reporting its
// initialization status, e.g., it called os.Exit, panicked or was killed.
var errNoReport = errors.New("child process died without reporting its initialization status")

// noReportError returns the context cancellation cause for a child process
// that has died with the given exit status. It is the initialization status
// when the child has not reported one.
func noReportError(childStatus error) error {
	if childStatus == nil {
		return fmt.Errorf("%w (exited successfully)", errNoReport)
	}
	return fmt.Errorf("%w (%w)", errNoReport, childStatus)
}

// Wrap creates a command wrapper named `run` over the input command. The
// returned command adds -background, -restart, -self-monitor and -stop flags,
// and on Windows -windows-service, to the input command to turn it into a daemon-izable service. If the input command
// implements `interface { LocksDir() string }`, daemon lock files required for
// synchronization will be created in that directory; LocksDirFor derives one
// from the service's data directory, so that the lock protects that data.
// Otherwise, or when LocksDir returns an empty string, they are created in a
// private per-user directory, /tmp/runcmd-<uid> on Unix and %TEMP%\runcmd on
// Windows. On Unix, the run command refuses a locks dir that another user
// owns, since whoever owns it can replace its sockets, and with them hold the
// lock and shut the service down.
//
// If the input command implements `interface { LogsDir() string }`, the events
// that a Windows service writes to the event log name that directory as the
// place of its log files. It is called after the command's Check.
func Wrap(other cli.Command) cli.Command {
	_, fset, cmdf := other.Command()
	if fset == nil {
		fset = flag.NewFlagSet("run", flag.ContinueOnError)
	}
	newCmd := &RunCmd{cmd: other, main: cmdf}
	newCmd.setFlags(fset)
	return cli.NewCommand("run", newCmd.run, fset, "Runs as a background/foreground/monitored service")
}
