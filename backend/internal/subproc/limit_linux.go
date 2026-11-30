//go:build linux

package subproc

import "golang.org/x/sys/unix"

// limitMemory caps the address space of the running process pid. The helper
// programs share the backend container's memory; a crafted upload (a page
// declared a few metres wide, an image that unpacks to gigapixels) must make
// the helper fail its allocation, not push the whole container into the OOM
// killer.
func limitMemory(pid int, bytes uint64) error {
	return unix.Prlimit(pid, unix.RLIMIT_AS, &unix.Rlimit{Cur: bytes, Max: bytes}, nil)
}
