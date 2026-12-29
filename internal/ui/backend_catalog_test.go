package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/catalog"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
)

func TestBackendChoicesMatchSelectionPolicy(t *testing.T) {
	var choices []string
	for _, f := range samplePageSettings() {
		if f.key == "playback_backend" {
			choices = f.options
		}
	}
	if !slices.Equal(choices, catalog.IDs()) {
		t.Fatal(choices)
	}
	const line = "backend "
	got := value(t, candidatesFor(completionContextAt(line, len(line))))
	if !slices.Equal(got, catalog.LiveIDs()) {
		t.Fatal(got)
	}
	spec, ok := commandLookup("backend")
	if !ok || spec.Args != "["+strings.Join(got, "|")+"]" {
		t.Fatal(spec.Args)
	}
	for _, id := range choices {
		cfg := config.DefaultConfig()
		cfg.PlaybackBackend = id
		cfg.Normalize()
		if cfg.PlaybackBackend != id {
			t.Fatalf("lost %s in settings", id)
		}
		next := backendForSave(cfg, map[string]bool{"playback_backend": true}, "")
		if slices.Contains(got, id) && next != id || !slices.Contains(got, id) && next != "" {
			t.Errorf("saving %s selected %q", id, next)
		}
	}
}
