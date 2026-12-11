// Copyright (c) 2026 Visvasity LLC

package runcmd

// useLocksBaseRoot does nothing on Windows, where the per-user locks base dir,
// the default locks dir, lives under %TEMP%, which TestMain points at the test
// directory.
func useLocksBaseRoot(dir string) {}
