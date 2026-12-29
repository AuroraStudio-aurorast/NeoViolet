package cmd

import (
	"testing"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/startup"
)

func TestMPDPlaybackOverrides(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.MPD.Partition = "saved"
	before := cfg.MPD
	flags := rootCmd.Flags()
	for key, value := range map[string]string{"backend": "mpd", "mpd-partition": "", "mpd-address": "example.org:6601", "mpd-music-dir": t.TempDir()} {
		f := flags.Lookup(key)
		if f == nil {
			t.Fatal(key)
		}
		old, changed := f.Value.String(), f.Changed
		t.Cleanup(func() { _ = f.Value.Set(old); f.Changed = changed })
		if err := flags.Set(key, value); err != nil {
			t.Fatal(err)
		}
	}
	settings := playbackTarget(rootCmd, cfg)
	name, target := settings.PlaybackBackend, settings.MPD
	if name != "mpd" || target.Address != "example.org:6601" || target.Partition != "" || target.MusicDir == "" {
		t.Fatal(name, target)
	}
	if cfg.MPD != before || cfg.PlaybackBackend != "beep" {
		t.Fatal("overrides persisted")
	}
	if _, err := (startup.BackendOverride{}).StartupFactory(name, settings); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"", "other"} {
		if _, err := (startup.BackendOverride{}).StartupFactory(invalid, settings); err == nil {
			t.Fatalf("invalid backend %q accepted", invalid)
		}
	}
	if _, err := (startup.BackendOverride{}).StartupFactory("mpd", config.Config{}); err == nil {
		t.Fatal("empty target accepted")
	}
}
