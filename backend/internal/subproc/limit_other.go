//go:build !linux

package subproc

// limitMemory is Linux-only (prlimit); elsewhere (a developer's machine) the
// helper runs unlimited.
func limitMemory(int, uint64) error { return nil }
