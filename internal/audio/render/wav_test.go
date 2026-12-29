package render

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/media"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/pcm"
)

func wavInput(t *testing.T) *pcm.Reader {
	t.Helper()
	r, err := pcm.Open(t.Context(), filepath.Join("..", "..", "..", "testdata", "test_opus.opus"), pcm.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

func TestPrepareWAV(t *testing.T) {
	w, err := prepareWAV(t.Context(), wavInput(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	path := w.File().Name()
	// #nosec G304 -- private file just created by prepareWAV.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 44+240000*4 || int(binary.LittleEndian.Uint32(data[4:])) != len(data)-8 ||
		int(binary.LittleEndian.Uint32(data[40:])) != len(data)-44 {
		t.Fatalf("incorrect WAV length, file size %d", len(data))
	}
	r, err := pcm.OpenBytes(t.Context(), data, pcm.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	var dst [100][2]float64
	if n, err := r.ReadFrames(t.Context(), dst[:]); err != nil || n != len(dst) || r.SampleRate() != 48000 || dst == [100][2]float64{} {
		t.Fatalf("round trip: %d frames, %d Hz, %v", n, r.SampleRate(), err)
	}
	for range 2 {
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat after close: %v", err)
	}
}

// Cancel on the next read after the first block reaches disk, without a timer.
type cancelPartialWAV struct {
	context.Context
	dir    string
	cancel context.CancelFunc
}

func (c cancelPartialWAV) Err() error {
	entries, _ := os.ReadDir(c.dir)
	for _, entry := range entries {
		files, _ := os.ReadDir(filepath.Join(c.dir, entry.Name()))
		if len(files) == 1 {
			if info, err := files[0].Info(); err == nil && info.Size() > 44 {
				c.cancel()
			}
		}
	}
	return c.Context.Err()
}

func TestPrepareWAVFailureCleanup(t *testing.T) {
	r := wavInput(t)
	dir := t.TempDir()
	for _, key := range []string{"TMPDIR", "TEMP", "TMP"} {
		t.Setenv(key, dir)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if w, err := prepareWAV(ctx, r, 0); w != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled render: %v, %v", w, err)
	}
	partial, stop := context.WithCancel(t.Context())
	defer stop()
	if w, err := prepareWAV(cancelPartialWAV{partial, dir, stop}, r, 0); w != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("partially rendered WAV: %v, %v", w, err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if w, err := prepareWAV(t.Context(), r, 0); w != nil || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed reader: %v, %v", w, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("partial files: %v, %v", entries, err)
	}
}

func TestWAVLimitAndOwnership(t *testing.T) {
	tmp := t.TempDir()
	for _, key := range []string{"TMPDIR", "TEMP", "TMP"} {
		t.Setenv(key, tmp)
	}
	const bytes = 44 + 240000*4
	for _, limit := range []int64{43, bytes - 1, bytes} {
		src, err := media.Open(t.Context(), "../../../testdata/test_opus.opus")
		if err != nil {
			t.Fatal(err)
		}
		src.Title, src.Remote = "title", true
		path := src.Path
		wav, err := WAV(t.Context(), src, pcm.Options{}, limit)
		if src.File() != nil {
			t.Fatal("source not released")
		}
		if limit < bytes {
			if err == nil || wav != nil || !strings.Contains(err.Error(), "limit") {
				t.Fatalf("limit %d: %v", limit, err)
			}
		} else {
			if err != nil {
				t.Fatal(err)
			}
			if wav.Path != path || wav.Title != "title" || !wav.Remote || wav.Extension != ".wav" {
				t.Fatalf("lost identity: %+v", wav)
			}
			if err = wav.Close(); err != nil {
				t.Fatal(err)
			}
		}
		if entries, err := os.ReadDir(tmp); err != nil || len(entries) > 0 {
			t.Fatalf("leaked cache: %v %v", entries, err)
		}
	}
}
