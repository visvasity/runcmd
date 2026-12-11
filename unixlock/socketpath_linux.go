// Copyright (c) 2026 Visvasity LLC

package unixlock

// maxSocketPathLen is the longest socket path that Linux accepts: the 108-byte
// sun_path field holds a terminating NUL. Go's own check allows all 108 bytes,
// but binding to such a path fails with "invalid argument".
const maxSocketPathLen = 107
