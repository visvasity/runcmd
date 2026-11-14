// Copyright (c) 2025 Visvasity LLC

package unixlock

import (
	"errors"
	"syscall"
)

// wsaeconnrefused is the Winsock WSAECONNREFUSED error. The syscall package's
// ECONNREFUSED is a Go-invented value on Windows that Winsock never returns.
const wsaeconnrefused syscall.Errno = 10061

// lockIsFree reports whether an error from Owner means the lock is genuinely
// unheld. On Windows, connecting to an AF_UNIX socket path fails with
// WSAECONNREFUSED both when the socket file does not exist and when nothing is
// listening on it (a stale file left by a dead owner); it never fails with
// ERROR_FILE_NOT_FOUND. Any other error is ambiguous and must not be treated as
// free (see the Unix version).
func lockIsFree(err error) bool {
	return errors.Is(err, wsaeconnrefused)
}
