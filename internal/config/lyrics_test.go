package config

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics"
)

func TestLyricsDefaultSelectorsAreRegistered(t *testing.T) {
	priority := DefaultConfig().Lyrics.FormatPriority
	for i, name := range priority {
		if slices.Contains(priority[:i], name) {
			t.Errorf("duplicate default selector %q", name)
		}
		if _, ok := lyrics.Format(name); !ok && name != string(lyrics.Online) {
			t.Errorf("unknown default selector %q", name)
		}
	}
}

func TestLyricsPriorityPreservesExplicitSubset(t *testing.T) {
	cfg := DefaultConfig()
	if err := json.Unmarshal([]byte(`{"lyrics":{"format_priority":["srt","online","smi"]}}`), &cfg); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(cfg.Clone())
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Lyrics struct {
			Priority []string `json:"format_priority"`
		} `json:"lyrics"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Lyrics.Priority, []string{"srt", "online", "smi"}) {
		t.Fatalf("changed explicit format priority: %v", got.Lyrics.Priority)
	}
}
