package backup

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
)

// Exec runs an external program. It is an interface so the orchestration can be
// tested without pg_dump; production uses OSExec.
type Exec interface {
	Run(ctx context.Context, env []string, name string, args ...string) error
}

// OSExec runs programs for real. A failure carries the tail of the program's
// stderr, which is where pg_dump says what went wrong.
type OSExec struct{}

func (OSExec) Run(ctx context.Context, env []string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		tail := strings.TrimSpace(stderr.String())
		if len(tail) > 2000 {
			tail = "…" + tail[len(tail)-2000:]
		}
		if tail == "" {
			return fmt.Errorf("%s: %w", name, err)
		}
		return fmt.Errorf("%s: %w: %s", name, err, tail)
	}
	return nil
}

// pgConn splits a postgres:// URL into pg_dump connection flags and the
// environment carrying the password, so the password never appears in the
// process list.
func pgConn(rawURL string) (args, env []string, err error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid database URL")
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return nil, nil, fmt.Errorf("database URL must start with postgres://")
	}
	port := u.Port()
	if port == "" {
		port = "5432"
	}
	args = []string{
		"--host", u.Hostname(), "--port", port,
		"--username", u.User.Username(),
		"--dbname", strings.TrimPrefix(u.Path, "/"),
	}
	if pw, ok := u.User.Password(); ok {
		env = append(env, "PGPASSWORD="+pw)
	}
	if mode := u.Query().Get("sslmode"); mode != "" {
		env = append(env, "PGSSLMODE="+mode)
	}
	return args, env, nil
}
