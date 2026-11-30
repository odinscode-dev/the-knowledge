package subproc

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"
)

func TestCommand_DoesNotInheritTheBackendEnvironment(t *testing.T) {
	t.Setenv("JWT_SECRET", "topsecret")
	t.Setenv("KS_DATABASE_URL", "postgres://x:pw@db/x")
	cmd, cancel := Command(context.Background(), 10*time.Second, "env")
	defer cancel()
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "topsecret") || strings.Contains(string(out), "KS_DATABASE_URL") || strings.Contains(string(out), "JWT_SECRET") {
		t.Errorf("the helper saw the backend's environment:\n%s", out)
	}
	if !strings.Contains(string(out), "PATH=") {
		t.Errorf("the helper needs a PATH:\n%s", out)
	}
}

func TestCommand_IsKilledAtTheTimeout(t *testing.T) {
	cmd, cancel := Command(context.Background(), 200*time.Millisecond, "sleep", "30")
	defer cancel()
	start := time.Now()
	if err := cmd.Run(); err == nil {
		t.Fatal("a command past its time limit must fail")
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("the command was not stopped at its time limit (%v)", time.Since(start))
	}
}

func TestRun_StopsAHelperThatWantsTooMuchMemory(t *testing.T) {
	// tail keeps the last line, here 1 GB without a newline, in memory.
	cmd, cancel := Command(context.Background(), 10*time.Second, "tail", "-n", "1")
	defer cancel()
	cmd.Stdin = io.LimitReader(repeatByte('a'), 1_000_000_000)
	if err := Run(cmd, 256<<20); err == nil {
		t.Error("a helper asking for 1 GB under a 256 MB limit must fail")
	}
}

func TestRun_LetsANormalHelperFinish(t *testing.T) {
	cmd, cancel := Command(context.Background(), 10*time.Second, "echo", "hi")
	defer cancel()
	if err := Run(cmd, MemoryLimit); err != nil {
		t.Errorf("a small helper must run: %v", err)
	}
}

type repeatByte byte

func (b repeatByte) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(b)
	}
	return len(p), nil
}
