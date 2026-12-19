package media

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"
)

// An inherited stdin descriptor differs from os.Pipe: the child receives a
// blocking descriptor. Keep the writer open beyond the cancellation deadline.
func TestInheritedStdinCancellation(t *testing.T) {
	if os.Getenv("NEOVIOLET_TEST_PIPE_CHILD") == "1" {
		ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
		defer cancel()
		if _, err := ReadStdin(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("read returned %v", err)
		}
		return
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close(); _ = w.Close() }()
	if _, err = w.WriteString("RIFF"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// #nosec G204 -- rerun this test executable with a fixed filter and inherited stdin.
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestInheritedStdinCancellation$")
	cmd.Env = append(os.Environ(), "NEOVIOLET_TEST_PIPE_CHILD=1")
	cmd.Stdin = r
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("pipe child: %v (context: %v) %s", err, ctx.Err(), out)
	}
}
