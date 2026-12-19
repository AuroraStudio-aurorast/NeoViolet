package pcm

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestSeekAndDrain(t *testing.T) {
	fixtures := []string{"test_wav_no_metadata.wav", "test_flac_with_metadata.flac", "test_mp3_with_metadata.mp3", "test_mp2.mp2", "test_ogg_with_metadata.ogg", "test_alac.m4a", "test_opus.opus", "test_oga_with_metadata.oga"}
	// These exercise a real subprocess. Keep the pure Go matrix runnable on
	// hosts without the optional decoder.
	if os.Getenv("NEOVIOLET_APECLI") != "" {
		fixtures = append(fixtures, "test_ape.ape", "test_ape_mono.ape")
	}
	for _, name := range fixtures {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			r, err := Open(ctx, filepath.Join("..", "..", "..", "testdata", name), Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			s, ok := r.Seeker()
			if !ok {
				t.Fatal("no frame seek capability")
			}
			if err := s.SeekFrame(ctx, -1); !errors.Is(err, os.ErrInvalid) {
				t.Fatalf("negative seek: %v", err)
			}
			canceled, cancel := context.WithCancel(ctx)
			cancel()
			if err := s.SeekFrame(canceled, 0); !errors.Is(err, context.Canceled) {
				t.Fatalf("cancelled seek: %v", err)
			}
			var dst [1009][2]float64
			if n, err := r.ReadFrames(ctx, nil); n != 0 || err != nil {
				t.Fatalf("empty read: %d %v", n, err)
			}
			total := 0
			for {
				n, err := r.ReadFrames(ctx, dst[:])
				if errors.Is(err, io.EOF) && n == 0 {
					break
				}
				if err != nil || n <= 0 || total > s.Frames() {
					t.Fatalf("drain at %d: %d %v", total, n, err)
				}
				total += n
			}
			if total != s.Frames() {
				t.Fatalf("decoded %d, expected %d", total, s.Frames())
			}
			for _, target := range []int{0, s.Frames(), s.Frames() / 2, 0} {
				if err := s.SeekFrame(ctx, target); err != nil {
					t.Fatalf("seek %d: %v", target, err)
				}
				n, err := r.ReadFrames(ctx, dst[:])
				if target == s.Frames() {
					if n != 0 || !errors.Is(err, io.EOF) {
						t.Fatalf("seek end: %d %v", n, err)
					}
				} else if n == 0 || err != nil {
					t.Fatalf("seek %d: %d %v", target, n, err)
				}
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			if err := s.SeekFrame(ctx, 0); !errors.Is(err, os.ErrClosed) {
				t.Fatalf("closed seek: %v", err)
			}
		})
	}
}

type failedStream struct{ err error }

func (s failedStream) Stream([][2]float64) (int, bool) { return 0, false }
func (s failedStream) Err() error                      { return s.err }

func TestPCMReadPreservesTerminalError(t *testing.T) {
	want := errors.New("decoder stopped")
	src := failedStream{err: want}
	r := Reader{source: src, pull: func(dst [][2]float64) (int, bool) {
		dst[0] = [2]float64{.25, .5}
		return 1, false
	}}
	var dst [2][2]float64
	if n, err := r.ReadFrames(t.Context(), dst[:]); n != 1 || err != nil || dst[0] != [2]float64{.25, .5} {
		t.Fatalf("last block = %d, %v, %v", n, err, dst)
	}
	if n, err := r.ReadFrames(t.Context(), dst[:]); n != 0 || !errors.Is(err, want) {
		t.Fatalf("terminal error = %d, %v", n, err)
	}
}
