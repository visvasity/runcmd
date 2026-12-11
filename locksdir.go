// Copyright (c) 2026 Visvasity LLC

package runcmd

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
)

// LocksDirFor returns a locks dir for a service that keeps its data in
// dataDir, so that the single-instance lock protects that data directory: all
// processes of the current user that use the same data directory share the
// same lock, whatever path they reach it by. Processes of other users get
// their own locks dirs, so that no other user can block or answer for them.
//
// The locks dir is a short directory named by a hash of the data directory's
// path, in a private per-user base directory, so that lock socket paths stay
// within the Unix-domain socket path limit (about 104 bytes on macOS, 108 on
// Linux and Windows) however deep the data directory is, and so that it works
// when the data directory is on a network filesystem, where sockets do not.
//
// LocksDir() cannot return an error, so a command calls LocksDirFor in its
// Check method, which runcmd calls first, and returns the saved result from
// LocksDir.
func LocksDirFor(dataDir string) (dir string, err error) {
	// Every failure below returns an error that names the directory and the
	// cause, such as a base dir owned by another user, so it is logged once
	// here.
	defer func() {
		if err != nil {
			slog.Warn("could not derive the locks dir from the data dir", "data-dir", dataDir, "err", err)
		}
	}()

	base, err := locksBase()
	if err != nil {
		return "", err
	}
	return locksDirIn(base, dataDir)
}

// locksDirIn returns, and creates, the locks dir for dataDir under base.
func locksDirIn(base, dataDir string) (string, error) {
	if dataDir == "" {
		return "", errors.New("data directory is empty")
	}
	path, err := filepath.Abs(dataDir)
	if err != nil {
		return "", fmt.Errorf("could not make data directory %q absolute: %w", dataDir, err)
	}
	path, err = resolvePath(path)
	if err != nil {
		return "", fmt.Errorf("could not resolve data directory %q: %w", dataDir, err)
	}
	sum := sha256.Sum256([]byte(normalizePath(path)))
	dir := filepath.Join(base, hex.EncodeToString(sum[:8]))
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", fmt.Errorf("could not create locks dir %q: %w", dir, err)
	}
	return dir, nil
}

// resolvePath resolves the symbolic links in the longest part of the absolute
// path that exists, and appends the rest, so that the same directory gives the
// same path whatever path reaches it, and before and after it is created. On
// macOS, for example, /tmp is a link to /private/tmp.
func resolvePath(path string) (string, error) {
	rest := ""
	for {
		real, err := filepath.EvalSymlinks(path)
		if err == nil {
			return filepath.Join(real, rest), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(path)
		if parent == path {
			return "", err
		}
		rest = filepath.Join(filepath.Base(path), rest)
		path = parent
	}
}
