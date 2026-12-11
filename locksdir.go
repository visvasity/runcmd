// Copyright (c) 2026 Visvasity LLC

package runcmd

import (
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"path/filepath"
)

// LocksDirFor returns a locks dir for a service that keeps its data in
// dataDir, so that the single-instance lock protects that data directory: all
// processes of the current user that name the same data directory share the
// same lock. Processes of other users get their own locks dirs, so that no
// other user can block or answer for them. A command returns it from its
// LocksDir method.
//
// The locks dir is a short directory named by a hash of the data directory's
// absolute path, in a private per-user base directory, so that lock socket
// paths stay within the Unix-domain socket path limit (about 104 bytes on
// macOS, 108 on Linux and Windows) however deep the data directory is, and so
// that it works when the data directory is on a network filesystem, where
// sockets do not. The path is not resolved further: a data directory reached
// through a symbolic link gets a different locks dir than its target.
//
// LocksDirFor only computes the path. The run command creates the base
// directory and checks that no other user owns it before it uses the locks
// dir.
func LocksDirFor(dataDir string) string {
	if dataDir == "" {
		slog.Warn("the data dir is empty; its locks dir depends on the working directory")
	}
	path, err := filepath.Abs(dataDir)
	if err != nil {
		slog.Warn("could not make the data dir absolute; its locks dir depends on the working directory", "data-dir", dataDir, "err", err)
		path = filepath.Clean(dataDir)
	}
	sum := sha256.Sum256([]byte(normalizePath(path)))
	return filepath.Join(locksBase(), hex.EncodeToString(sum[:8]))
}
