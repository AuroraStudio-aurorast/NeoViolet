package mpd

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Use a private socket and a null output. A developer's default MPD instance
// and audio device must never be touched by the automated integration suite.
func startTestDaemon(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "mpd-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "socket")
	conf := filepath.Join(dir, "mpd.conf")
	settings := `bind_to_address "` + socket + `"
audio_output {
 type "null"
 name "test"
 mixer_type "software"
}
`
	if err = os.WriteFile(conf, []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "mpd", "--no-daemon", "--stderr", "mpd.conf")
	cmd.Dir = dir
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if info, err := os.Stat(socket); err == nil && info.Mode()&os.ModeSocket != 0 {
			return socket
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("MPD did not create its private socket")
	return ""
}
