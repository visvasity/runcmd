// Copyright (c) 2026 Visvasity LLC

//go:build !linux && !windows

package unixlock

// maxSocketPathLen is the longest socket path that macOS and the BSDs accept:
// the 104-byte sun_path field must hold a terminating NUL.
const maxSocketPathLen = 103
