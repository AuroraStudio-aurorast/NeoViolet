package collection

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playlist"
)

func TestPlaylistLoadRejectsSupersededAndBrokenDocuments(t *testing.T) {
	config.SetXDGConfig(true)
	t.Cleanup(func() { config.SetXDGConfig(false) })
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var p Playlists
	first := p.StartLoad()()
	lists := []playlist.List{{ID: "a", Name: "A"}}
	if err := playlist.Save(first.path, lists); err != nil {
		t.Fatal(err)
	}
	next := p.StartLoad()
	if p.FinishLoad(first) || !p.Loading || p.StartSave(nil, nil) != nil {
		t.Fatal("stale load changed pending state")
	}
	if !p.FinishLoad(next()) || len(p.Lists) != 1 || p.Lists[0].ID != "a" {
		t.Fatal("latest load missing")
	}
	if err := os.WriteFile(p.Path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if p.FinishLoad(p.StartLoad()()) || p.LoadErr == nil || len(p.Lists) != 1 || p.StartSave(nil, nil) != nil {
		t.Fatal("failed refresh replaced data or allowed overwriting the broken document")
	}
}

func TestPlaylistSavePublishesOnceAndRetainsSnapshotOnFailure(t *testing.T) {
	dir := t.TempDir()
	p := Playlists{Loaded: true, Path: filepath.Join(dir, "playlists.json")}
	missing := filepath.Join(dir, "missing.wav")
	tracks := []library.Track{{Path: missing}, {Path: "https://example.com/song"}}
	lists := []playlist.List{{ID: "a", Name: "A", Tracks: tracks}}
	save := p.StartSave(lists, tracks)
	if save == nil || p.StartLoad() != nil || p.StartSave(nil, nil) != nil {
		t.Fatal("pending write did not exclude other tasks")
	}
	result := save()
	if result.Err != nil || len(p.Lists) != 0 || len(p.Unavailable) != 0 {
		t.Fatalf("invalid pending state: %v", result.Err)
	}
	if !p.FinishSave(result) || len(p.Lists) != 1 || len(p.Unavailable) != 1 || p.Unavailable[missing] == "" {
		t.Fatal("save did not publish snapshot and missing local paths together")
	}
	if err := os.Remove(p.Path); err != nil {
		t.Fatal(err)
	}
	p.Path = dir
	retry := p.StartSave(nil, nil)
	if p.FinishSave(save()) {
		t.Fatal("replayed completion replaced a new write")
	}
	if _, err := os.Stat(filepath.Join(dir, "playlists.json")); !os.IsNotExist(err) {
		t.Fatal("replayed worker wrote the snapshot again")
	}
	failed := retry()
	if failed.Err == nil || !p.FinishSave(failed) || len(p.Lists) != 1 || p.Unavailable[missing] == "" {
		t.Fatal("failed save changed the published snapshot")
	}
}
