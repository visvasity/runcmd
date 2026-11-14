// Copyright (c) 2025 Visvasity LLC

//go:build !windows

package unixlock

import (
	"errors"
	"syscall"
)

// lockIsFree reports whether an error from Owner means the lock is genuinely
// unheld: either the socket file does not exist (ENOENT) or nothing is
// listening on it (ECONNREFUSED), which is what a dead owner leaves behind. Any
// other error (timeout, connection reset, a garbled or non-numeric reply) is
// ambiguous — a live owner may still hold the lock — so it must not be treated
// as free, otherwise TryLock would steal a lock that is still held.
func lockIsFree(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT)
}
