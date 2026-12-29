package mpv

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Exercise the same inherited duplex handle mpv receives, without requiring
// a player installation on the Windows test host.
func TestWindowsInheritedPipe(t *testing.T) {
	if os.Getenv("NEOVIOLET_PIPE_HELPER") == "1" {
		raw, ok := strings.CutPrefix(os.Args[len(os.Args)-1], "--input-ipc-client=handle://")
		handle, err := strconv.ParseUint(raw, 10, 32)
		if !ok || err != nil {
			t.Fatalf("invalid inherited handle: %q", raw)
		}
		child := os.NewFile(uintptr(handle), "child")
		defer func() { _ = child.Close() }()
		if _, err := io.CopyN(child, child, 4); err != nil {
			t.Fatal(err)
		}
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	// #nosec G204 -- exe is this test binary, running the inherited-pipe helper.
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestWindowsInheritedPipe$", "--")
	cmd.Env = append(os.Environ(), "NEOVIOLET_PIPE_HELPER=1")
	cmd.Stderr = os.Stderr
	conn, err := launch(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(); _ = cmd.Wait() }()
	if err := conn.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprint(conn, "ping"); err != nil {
		t.Fatal(err)
	}
	var buf [4]byte
	if _, err := io.ReadFull(conn, buf[:]); err != nil || string(buf[:]) != "ping" {
		t.Fatalf("read %q: %v", buf, err)
	}
}
