package lyrics

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCanceledLyricInput(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "track.lrc")
	if err := os.Mkdir(first, 0700); err != nil {
		t.Fatal(err)
	}
	if path := findSidecarWithExt(filepath.Join(dir, "track.mp3"), ".lrc"); path != "" {
		t.Fatal("directory treated as lyric file")
	}
	f, err := os.CreateTemp(dir, "input")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	}()
	ctx, cancel := context.WithCancel(t.Context())
	input := lyricInput{File: f, ctx: ctx}
	cancel()
	if _, err := input.Read(make([]byte, 1)); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled input: %v", err)
	}
}
