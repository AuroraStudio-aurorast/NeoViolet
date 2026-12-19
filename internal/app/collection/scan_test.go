package collection

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
)

func TestRescanSupersedesPendingWork(t *testing.T) {
	var scanner Scanner
	roots := []string{t.TempDir()}
	old := scanner.Rescan(roots, true)
	active := scanner.Rescan(roots, false)
	if _, ok := old.Next(); ok || scanner.Current(old) || !scanner.Current(active) {
		t.Fatal("superseded worker still active")
	}
	if scanner.Rescan(nil, false) != nil || scanner.Current(active) {
		t.Fatal("empty roots did not invalidate current worker")
	}
	if _, ok := active.Next(); ok {
		t.Fatal("canceled scan delivered an event")
	}
}

func TestRescanRestoresSnapshotAndCommitsFreshCache(t *testing.T) {
	config.SetXDGConfig(true)
	t.Cleanup(func() { config.SetXDGConfig(false) })
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	roots := []string{t.TempDir()}
	path := filepath.Join(roots[0], "one.wav")
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	result, err := library.Scan(ctx, roots, func(string) bool { return true }, func(context.Context, string) (library.Track, error) { return library.Track{Title: "Cached"}, nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := config.CacheDir()
	if err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(filepath.Dir(dir), "library.json")
	if err = library.SaveCache(ctx, store, result.Cache); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	var scanner Scanner
	defer scanner.Cancel()
	scan := scanner.Rescan(roots, true)
	roots[0] = t.TempDir()
	first, ok := scan.Next()
	if !ok || len(first.Tracks) != 1 || first.Tracks[0].Title != "Cached" {
		t.Fatalf("initial snapshot = %+v", first)
	}
	progress, ok := scan.Next()
	if !ok || progress.Done != 1 || progress.Total != 1 {
		t.Fatalf("progress = %+v", progress)
	}
	final, ok := scan.Next()
	if !ok || final.Err != nil || final.Result == nil || len(final.Result.Issues) != 1 || len(final.Result.Tracks) != 1 {
		t.Fatalf("completion = %+v", final)
	}
	if _, ok = scan.Next(); ok {
		t.Fatal("unexpected event after completion")
	}
	cache, err := library.LoadCache(store)
	if err != nil || len(cache.Entries) != 0 {
		t.Fatalf("failed probe remained cached: %v", err)
	}
}
