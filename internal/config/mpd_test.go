package config

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestPlaybackBackendConfig(t *testing.T) {
	cfg := DefaultConfig()
	if err := json.Unmarshal([]byte(`{"playback_mode":"shuffle"}`), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.PlaybackBackend != "beep" || cfg.MPD != (MPDConfig{Address: "127.0.0.1:6600"}) {
		t.Fatalf("legacy defaults: %q %+v", cfg.PlaybackBackend, cfg.MPD)
	}
	cfg.PlaybackBackend = "unknown"
	if !cfg.Normalize() || cfg.PlaybackBackend != "beep" || cfg.Normalize() {
		t.Fatal("invalid backend should normalize to beep once")
	}
	if err := json.Unmarshal([]byte(`{"playback_backend":"mpd","mpd":{"partition":"Music room","password":"ignored"}}`), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Normalize() || cfg.PlaybackBackend != "mpd" {
		t.Fatal("normalization changed MPD selection")
	}
	data, err := json.Marshal(cfg.MPD)
	if err != nil || string(data) != `{"address":"127.0.0.1:6600","partition":"Music room","music_dir":""}` {
		t.Fatalf("MPD configuration: %s %v", data, err)
	}
}

func TestMPDValidate(t *testing.T) {
	local := filepath.Join(t.TempDir(), "not mounted")
	for _, address := range []string{DefaultMPDAddress, "music.local:65535", "[::1]:6600", "/run/mpd/socket"} {
		cfg := MPDConfig{Address: address, MusicDir: local, Partition: "Music room"}
		if err := cfg.Validate(); err != nil {
			t.Errorf("%q: %v", address, err)
		}
	}
	for _, address := range []string{"", "music", "host:0", "host:65536", "host:abc", ":6600", "[bogus]:6600", "secret@host:6600", "bad host:6600", "mpd://music:6600", `C:\Music\socket`, "/run/mpd/socket\n"} {
		if err := (MPDConfig{Address: address}).Validate(); err == nil {
			t.Errorf("accepted invalid address %q", address)
		}
	}
	for _, cfg := range []MPDConfig{
		{Address: DefaultMPDAddress, Partition: "room\nclear"},
		{Address: DefaultMPDAddress, Partition: " "},
		{Address: DefaultMPDAddress, MusicDir: "relative"},
		{Address: DefaultMPDAddress, MusicDir: local + "\x00"},
	} {
		if err := cfg.Validate(); err == nil {
			t.Errorf("accepted invalid config %+v", cfg)
		}
	}
}

func TestSaveRejectsMPDCredentials(t *testing.T) {
	SetXDGConfig(true)
	t.Cleanup(func() { SetXDGConfig(false) })
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := DefaultConfig()
	cfg.MPD.Address = "secret@localhost:6600"
	if err := cfg.Save(); err == nil || Exists() {
		t.Fatal("saved credentials as an MPD address")
	}
}
