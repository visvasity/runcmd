// Copyright (c) 2026 Visvasity LLC

package unixlock

// maxSocketPathLen is the longest socket path that Windows accepts: the
// 108-byte sun_path field must hold a terminating NUL.
const maxSocketPathLen = 107
