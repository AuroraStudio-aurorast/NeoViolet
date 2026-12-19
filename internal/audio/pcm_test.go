package audio_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/miditest"
)

func pcmFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPCMInputs(t *testing.T) {
	// Two mono 16-bit frames at 8 kHz.
	wav := []byte("RIFF\x28\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x04\x00\x00\x00\x00\x10\x00\xf0")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(wav) }))
	defer server.Close()
	for name, path := range map[string]string{"file": pcmFile(t, "sample.wav", wav), "http": server.URL + "/sample.wav", "bytes": ""} {
		t.Run(name, func(t *testing.T) {
			var r *audio.PCMReader
			var err error
			if path == "" {
				r, err = audio.OpenPCMBytes(t.Context(), wav, audio.PCMOptions{})
			} else {
				r, err = audio.OpenPCM(t.Context(), path, audio.PCMOptions{})
			}
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			if r.SampleRate() != 8000 {
				t.Fatalf("sample rate = %d", r.SampleRate())
			}
			var dst [8][2]float64
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if n, err := r.ReadFrames(ctx, dst[:]); n != 0 || !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled read = %d, %v", n, err)
			}
			n, err := r.ReadFrames(t.Context(), dst[:])
			if n != 2 || err != nil || dst[0] != [2]float64{.125, .125} || dst[1] != [2]float64{-.125, -.125} {
				t.Fatalf("read = %d, %v, %v", n, err, dst)
			}
			for range 2 {
				if n, err := r.ReadFrames(t.Context(), dst[:]); n != 0 || !errors.Is(err, io.EOF) {
					t.Fatalf("end = %d, %v", n, err)
				}
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := r.ReadFrames(t.Context(), dst[:]); !errors.Is(err, os.ErrClosed) {
				t.Fatalf("closed read = %v", err)
			}
		})
	}
}

func TestPCMFiniteSynthesis(t *testing.T) {
	sf := pcmFile(t, "test.sf2", miditest.SF2(nil))
	midi := miditest.SMF(0, 120, []byte{0, 0x90, 60, 100, 0x81, 0x70, 0x80, 60, 0, 0, 255, 47, 0})
	mod, err := os.ReadFile("synth/testdata/minimal.mod")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		data    []byte
		backend string
	}{
		{"midi", midi, "auto"}, {"tracker", mod, "gotracker"}, {"auto", mod, "auto"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var first int
			for _, size := range []int{1021, 4096} {
				r, err := audio.OpenPCMBytes(t.Context(), tc.data, audio.PCMOptions{SoundfontPath: sf, TrackerBackend: tc.backend})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = r.Close() }()
				if r.SampleRate() != 44100 {
					t.Fatalf("sample rate = %d", r.SampleRate())
				}
				buf := make([][2]float64, size)
				total := 0
				for {
					n, err := r.ReadFrames(t.Context(), buf)
					total += n
					if errors.Is(err, io.EOF) {
						break
					}
					if err != nil || n == 0 || total > 44100*30 {
						t.Fatalf("invalid read after %d frames: %d, %v", total, n, err)
					}
				}
				if total == 0 || first != 0 && total != first {
					t.Fatalf("frame counts %d and %d", first, total)
				}
				// The MIDI fixture has a one-second note and a two-second release.
				if tc.name == "midi" && total != 3*44100 {
					t.Fatalf("MIDI length = %d", total)
				}
				first = total
			}
		})
	}
}

func TestPCMOpenCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := audio.OpenPCM(ctx, "missing.wav", audio.PCMOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := audio.OpenPCMBytes(ctx, nil, audio.PCMOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestPCMTemporaryFiles(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, dir)
	}
	midi := miditest.SMF(0, 120, []byte{0, 0x90, 60, 100, 0x81, 0x70, 0x80, 60, 0, 0, 255, 47, 0})
	if _, err := audio.OpenPCMBytes(t.Context(), midi, audio.PCMOptions{}); err == nil {
		t.Fatal("MIDI opened without SoundFont")
	}
	mod, err := os.ReadFile("synth/testdata/minimal.mod")
	if err != nil {
		t.Fatal(err)
	}
	r, err := audio.OpenPCMBytes(t.Context(), mod, audio.PCMOptions{TrackerBackend: "gotracker"})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("temporary files after failed open and close: %v, %v", entries, err)
	}
}

// Both fixtures contain five seconds of audio, including a short final ALAC
// packet and Opus pre-skip and end padding.
func TestPCMContainerBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name string
		rate int
	}{{"test_alac.m4a", 44100}, {"test_opus.opus", 48000}} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := audio.OpenPCM(t.Context(), filepath.Join("..", "..", "testdata", tc.name), audio.PCMOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			buf := make([][2]float64, 1021)
			total := 0
			for total < 6*tc.rate {
				n, err := r.ReadFrames(t.Context(), buf)
				total += n
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil || n == 0 {
					t.Fatalf("read = %d, %v", n, err)
				}
			}
			if total != 5*tc.rate {
				t.Fatalf("got %d frames, want %d", total, 5*tc.rate)
			}
		})
	}
}
