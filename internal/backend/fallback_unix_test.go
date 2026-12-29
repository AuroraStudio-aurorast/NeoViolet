//go:build darwin || linux

package backend

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/catalog"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

// Exercise the real Beep decoder without starting an OS audio device.
type mutedBeep struct{ *audio.Player }

func (*mutedBeep) Play() error     { return nil }
func (*mutedBeep) IsPlaying() bool { return true }

// Simulate an installed executable which exits before answering its first IPC
// request. No PATH probe can detect this particular failure.
func brokenExecutable(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	broken, err := exec.LookPath("false")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(broken, filepath.Join(dir, "mpv")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("TMPDIR", dir)
	return dir
}

func TestBrokenBackendReusesDownload(t *testing.T) {
	dir := brokenExecutable(t)
	data, err := os.ReadFile("../../testdata/test_wav_no_metadata.wav")
	if err != nil {
		t.Fatal(err)
	}
	var gets atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if gets.Add(1) != 1 {
			http.Error(w, "expired", http.StatusGone)
			return
		}
		_, _ = w.Write(data)
	}))
	defer server.Close()
	factory, err := Factory("mpv", "")
	if err != nil {
		t.Fatal(err)
	}
	driver := playback.NewEngine(&playback.Controller{
		Backend: "mpv", Factory: factory, Fallback: catalog.Fallback,
		Resolve: mutedFactory,
	})
	defer driver.Close()
	sub := driver.Subscribe()
	defer sub.Close()
	open := driver.Submit(playback.Command{Kind: playback.Open, Path: server.URL + "/music.wav?key=secret"})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case err, ok := <-open.OpenResult:
		if !ok || err != nil {
			t.Fatalf("open receipt: %v, %v", ok, err)
		}
	case <-ctx.Done():
		t.Fatal("open never completed")
	}
	for {
		r, ok := sub.Next(ctx)
		if !ok {
			t.Fatal("missing accepted transition")
		}
		if r.Event == playback.Accepted {
			if r.FallbackFrom != "mpv" {
				t.Fatal("missing fallback notification")
			}
			break
		}
	}
	s := driver.Snapshot()
	if s.Backend != "beep" || s.NextBackend != "beep" || s.Loading || !s.IsPlaying || s.TrackID != open.Snapshot.LoadID || gets.Load() != 1 || strings.Contains(s.Path, "secret") {
		t.Fatalf("invalid fallback: %+v, downloads %d", s, gets.Load())
	}
	driver.Close()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("leaked cache: %v %v", entries, err)
	}
}

func mutedFactory(name, executable string) (playback.PlayerFactory, error) {
	if name != "beep" {
		return Factory(name, executable)
	}
	return func(playback.Options) playback.LoadablePlayer { return &mutedBeep{audio.NewPlayer()} }, nil
}

func TestRemovedExecutableDoesNotReadStdinTwice(t *testing.T) {
	dir := brokenExecutable(t)
	factory, err := Factory("mpv", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "mpv")); err != nil {
		t.Fatal(err)
	}
	var reads int
	c := &playback.Controller{
		Backend: "mpv", Factory: factory, Fallback: catalog.Fallback, Resolve: mutedFactory,
		Input: func(context.Context) ([]byte, error) {
			reads++
			return os.ReadFile("../../testdata/test_wav_no_metadata.wav")
		},
	}
	defer c.Close()
	r := c.Submit(playback.Command{Kind: playback.Open, Path: "-"})
	for range 2 {
		if r.Work == nil {
			t.Fatalf("missing attempt: %+v", r)
		}
		r = c.Complete(r.Work())
	}
	if reads != 1 || r.Event != playback.Accepted || r.Snapshot.Backend != "beep" || r.Snapshot.Path != "stdin" || r.Snapshot.Duration <= 0 {
		t.Fatalf("stdin read %d times: %+v", reads, r)
	}
	c.Close()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("leaked stdin cache: %v %v", entries, err)
	}
}
