// Package subproc runs the helper programs that read uploaded files (office2pdf,
// tesseract, pdftoppm) with the least they need: a time limit and a clean
// environment. The backend's own environment holds the database password and the
// JWT secret; a parser that a crafted upload takes over must not find them there.
package subproc

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"
)

// Env is all a helper program gets: where to find programs, a locale, and the
// temporary directory it works in. Nothing of the backend's own environment.
func Env() []string {
	tmp := os.TempDir()
	return []string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"LANG=C.UTF-8",
		"HOME=" + tmp,
		"TMPDIR=" + tmp,
	}
}

// Command prepares bin with the clean environment, killed when timeout passes or
// ctx ends. The caller must call the returned cancel func when the command is done.
func Command(ctx context.Context, timeout time.Duration, bin string, args ...string) (*exec.Cmd, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = Env()
	// Give a killed process a moment, then stop waiting for its pipes: a
	// grandchild holding them open must not hang the request.
	cmd.WaitDelay = 5 * time.Second
	return cmd, cancel
}

// MemoryLimit is the address space a helper that reads an uploaded file may use.
// (office2pdf, tesseract, pdftoppm.)
// Far above what a normal page or image needs (a 300 dpi A4 page is ~35 MB), and
// below the backend container's memory so that a runaway helper dies alone.
const MemoryLimit = 640 << 20

// Run starts cmd, caps its address space at memBytes and waits for it, like
// cmd.Run with a memory limit. If the limit cannot be applied the helper is
// killed and the error returned: running it unlimited would silently drop the
// protection.
func Run(cmd *exec.Cmd, memBytes uint64) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	if err := limitMemory(cmd.Process.Pid, memBytes); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return fmt.Errorf("limit helper memory: %w", err)
	}
	return cmd.Wait()
}
