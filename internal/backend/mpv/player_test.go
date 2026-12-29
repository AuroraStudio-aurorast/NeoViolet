package mpv

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/miditest"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

func realPlayer(t *testing.T) *player {
	t.Helper()
	if os.Getenv("TEST_MPV") == "" {
		t.Skip("set TEST_MPV=1 to run mpv IPC tests")
	}
	factory, err := Factory("")
	if err != nil {
		t.Fatal(err)
	}
	p := factory(playback.Options{TrackerBackend: "auto"}).(*player)
	p.args = append(p.args, "--ao=null")
	t.Cleanup(func() { _ = p.Close() })
	return p
}

func TestNativePlayback(t *testing.T) {
	p := realPlayer(t)
	path := filepath.Join("..", "..", "..", "testdata", "test_opus.opus")
	if err := p.OpenContext(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	if p.input == nil || p.input.File().Name() != path || p.Path() != path || p.IsPlaying() || p.Duration() < 4*time.Second {
		t.Fatalf("prepare: %q %s", p.Path(), p.Duration())
	}
	p.SetVolume(.4)
	if err := p.Play(); err != nil {
		t.Fatal(err)
	}
	until(t, func() bool { return p.IsPlaying() && p.Position() > 0 })
	p.Pause()
	if p.IsPlaying() {
		t.Fatal("pause was ignored")
	}
	if err := p.Seek(p.Duration() - 300*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := p.Play(); err != nil {
		t.Fatal(err)
	}
	until(t, func() bool {
		ended, err := p.PlaybackEnd()
		if err != nil {
			t.Fatal(err)
		}
		return ended
	})
	if p.IsPlaying() {
		t.Fatal("still playing at EOF")
	}
	if err := p.Seek(0); err != nil {
		t.Fatal(err)
	}
	if err := p.Play(); err != nil {
		t.Fatal(err)
	}
	until(t, func() bool { return p.IsPlaying() && p.Position() > 0 && p.Position() < time.Second })
}

func until(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !check() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for mpv")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestMIDIFallback(t *testing.T) {
	p := realPlayer(t)
	dir := t.TempDir()
	p.options.SoundfontPath = filepath.Join(dir, "test.sf2")
	if err := os.WriteFile(p.options.SoundfontPath, miditest.SF2(nil), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "score.mid")
	if err := os.WriteFile(path, miditest.SMF(0, 120, []byte{0, 0x90, 60, 100, 0x81, 0x70, 0x80, 60, 0, 0, 255, 47, 0}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := p.OpenContext(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	if p.Path() != path || p.input == nil || p.input.Extension != ".wav" || p.Duration() != 3*time.Second {
		t.Fatalf("MIDI fallback: %q %v", p.Path(), p.Duration())
	}
	tmp := p.input.File().Name()
	if err := p.Play(); err != nil {
		t.Fatal(err)
	}
	until(t, func() bool { return p.Position() > 0 })
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatal("temporary WAV leaked")
	}
}

func TestCancelledOpen(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	p := &player{}
	if err := p.OpenContext(ctx, "missing"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestMissingExecutable(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := Factory(""); err == nil {
		t.Fatal("mpv unavailable but backend selected")
	}
}

func TestProcessExitIsNotEOF(t *testing.T) {
	p := realPlayer(t)
	if err := p.OpenContext(t.Context(), filepath.Join("..", "..", "..", "testdata", "test_opus.opus")); err != nil {
		t.Fatal(err)
	}
	if err := p.Play(); err != nil {
		t.Fatal(err)
	}
	if err := p.session.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	until(t, func() bool { ended, _ := p.PlaybackEnd(); return ended })
	if _, err := p.PlaybackEnd(); !errors.Is(err, errDisconnected) || p.IsPlaying() {
		t.Fatalf("unexpected exit: %v", err)
	}
}

func TestSessionEvents(t *testing.T) {
	for _, tc := range []struct {
		name            string
		event           message
		natural, compat bool
	}{
		{"format", message{Event: "end-file", Reason: "error", FileError: "unrecognized file format"}, false, true},
		{"device", message{Event: "end-file", Reason: "error", FileError: "audio output init failed"}, false, false},
		{"stop", message{Event: "end-file", Reason: "stop"}, false, false},
		{"eof", message{Event: "end-file", Reason: "eof"}, true, false},
		{"keep-open", message{Event: "property-change", Name: "eof-reached", Data: []byte("true")}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &player{session: &session{}}
			p.session.event(message{Event: "property-change", Name: "time-pos", Data: []byte("1.25")})
			if p.Position() != 1250*time.Millisecond {
				t.Fatal("wrong clock")
			}
			p.session.event(tc.event)
			ended, err := p.PlaybackEnd()
			if !ended || (err == nil) != tc.natural || errors.Is(err, errFormat) != tc.compat || p.IsPlaying() {
				t.Fatalf("end: %v, %v", ended, err)
			}
		})
	}
}
