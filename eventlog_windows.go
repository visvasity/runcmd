// Copyright (c) 2026 Visvasity LLC

package runcmd

import (
	"errors"
	"fmt"
	"log/slog"

	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc/eventlog"
)

// The identifiers of the events of a service in the Windows event log.
const (
	eventStarted = 1
	eventStopped = 2
	eventFailed  = 3
)

// eventSourcesKey holds the event sources of the Application log.
const eventSourcesKey = `SYSTEM\CurrentControlSet\Services\EventLog\Application`

// eventWriter writes events to the Windows event log.
type eventWriter interface {
	Info(id uint32, msg string) error
	Error(id uint32, msg string) error
	Close() error
}

// openEventLog opens the Application log for events of the source, which is
// the name of the service. The Event Viewer shows the message of an event
// only for a source that the registry names, so the source is registered
// first, which an account without the rights of an administrator cannot do;
// its events are then shown with a note that their description is missing.
func openEventLog(source string) (eventWriter, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, eventSourcesKey+`\`+source, registry.QUERY_VALUE)
	switch {
	case err == nil:
		if err := key.Close(); err != nil {
			slog.Warn("service: could not close the registry key of the event source", "source", source, "err", err)
		}
	case errors.Is(err, registry.ErrNotExist):
		if err := eventlog.InstallAsEventCreate(source, eventlog.Info|eventlog.Warning|eventlog.Error); err != nil {
			slog.Warn("service: could not register the event source, so the Event Viewer shows its events without a description", "source", source, "err", err)
		}
	default:
		slog.Warn("service: could not look up the event source, so the Event Viewer may show its events without a description", "source", source, "err", err)
	}
	return eventlog.Open(source)
}

// events writes the events of one service to the Windows event log.
type events struct {
	w eventWriter

	// logsDir returns the directory of the log files of the service, or an
	// empty string.
	logsDir func() string
}

// details names the directory of the log files, for the reader of an event
// who wants to know more.
func (e *events) details() string {
	if dir := e.logsDir(); dir != "" {
		return fmt.Sprintf(" The log files of the service are in the directory %s.", dir)
	}
	return ""
}

func (e *events) started() {
	if err := e.w.Info(eventStarted, "The service has started."+e.details()); err != nil {
		slog.Warn("service: could not write the start of the service to the event log", "err", err)
	}
}

func (e *events) stopped() {
	if err := e.w.Info(eventStopped, "The service has stopped."+e.details()); err != nil {
		slog.Warn("service: could not write the stop of the service to the event log", "err", err)
	}
}

// failed writes the status of the command, and the stack of a command that
// panicked.
func (e *events) failed(status error) {
	msg := fmt.Sprintf("The service has failed: %v.", status) + e.details()
	if p := (*panicError)(nil); errors.As(status, &p) {
		msg += "\n\n" + string(p.stack)
	}
	if err := e.w.Error(eventFailed, msg); err != nil {
		slog.Warn("service: could not write the failure of the service to the event log", "status", status, "err", err)
	}
}

func (e *events) close() {
	if err := e.w.Close(); err != nil {
		slog.Warn("service: could not close the event log", "err", err)
	}
}
