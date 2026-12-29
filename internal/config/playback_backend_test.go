package config

import (
	"encoding/json"
	"testing"
)

func TestPlaybackBackendPreference(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{`{}`, "beep"}, {`{"playback_backend":"mpv"}`, "mpv"}, {`{"playback_backend":"unknown"}`, "beep"},
	} {
		cfg := DefaultConfig()
		if err := json.Unmarshal([]byte(tc.raw), &cfg); err != nil {
			t.Fatal(err)
		}
		cfg.Normalize()
		if cfg.PlaybackBackend != tc.want || cfg.Normalize() {
			t.Fatalf("%s: got %q, want stable %q", tc.raw, cfg.PlaybackBackend, tc.want)
		}
	}
}
