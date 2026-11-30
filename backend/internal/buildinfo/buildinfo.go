// Package buildinfo names the code a server runs: the commit the
// image was built from, set at build time (backend/Dockerfile, -ldflags -X). A build that was
// not given one says "unknown" rather than guess.
package buildinfo

// Version is the short commit hash of the build, or "unknown".
var Version = "unknown"
