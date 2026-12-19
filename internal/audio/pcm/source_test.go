package pcm

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/format"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/media"
)

func TestOpenSourceOwnership(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "test_wav_no_metadata.wav"))
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"decode", "cancel", "bad"} {
		t.Run(mode, func(t *testing.T) {
			inputData := data
			if mode == "bad" {
				inputData = []byte("broken")
			}
			src, err := media.Buffer("stdin", inputData)
			if err != nil {
				t.Fatal(err)
			}
			if err = src.Materialize(t.Context(), ""); err != nil {
				t.Fatal(err)
			}
			path := src.File().Name()
			if _, err = src.File().Seek(7, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if mode == "cancel" {
				cancel()
			}
			r, err := OpenSource(ctx, src, Options{})
			if mode == "decode" {
				if err != nil {
					t.Fatal(err)
				}
				if n, err := r.ReadFrames(ctx, make([][2]float64, 32)); err != nil || n == 0 {
					t.Fatalf("read: %d %v", n, err)
				}
				if err := r.Close(); err != nil {
					t.Fatal(err)
				}
			} else if err == nil || mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatalf("open error = %v", err)
			}
			// #nosec G703 -- path belongs to the temporary media file created in this test.
			if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("temporary media retained: %v", err)
			}
		})
	}
}

func TestCachedSourcePreservesRemotePolicy(t *testing.T) {
	src, err := media.Buffer("stdin", []byte("MThd\x00\x00\x00\x06\x00\x01\x00\x01\x00\x60"))
	if err != nil {
		t.Fatal(err)
	}
	src.Remote = true
	src.Extension = ".wav"
	if ext := format.DetectSource(src); ext != ".mid" {
		t.Fatalf("header lost to extension: %q", ext)
	}
	if _, err := OpenSource(t.Context(), src, Options{}); err == nil || err.Error() != "remote playback of .mid format is not supported" {
		t.Fatalf("remote policy lost: %v", err)
	}
}
