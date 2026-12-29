package startup

import (
	"os"
	"strings"
	"testing"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/catalog"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
)

func TestUnavailableSavedBackendRecovery(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("TERM_PROGRAM", "")
	cfg := config.DefaultConfig()
	cfg.PlaybackBackend = "mpv"
	m := New("", &cfg, false, 0, 0, BackendOverride{})
	defer m.Close()
	if m.host.Driver().Snapshot().NextBackend != "beep" || !strings.Contains(m.player.Error.Message, "mpv") || cfg.PlaybackBackend != "mpv" {
		t.Fatal("missing mpv must leave an editable preference and warn before using beep")
	}
}
func TestBackendOverridePreservesPreference(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("TERM_PROGRAM", "")
	cfg := config.DefaultConfig()
	cfg.PlaybackBackend = "mpv"
	factory, err := backend.Factory("beep", "")
	if err != nil {
		t.Fatal(err)
	}
	m := New("", &cfg, false, 0, 0, BackendOverride{Name: "beep", Factory: factory})
	defer m.Close()
	if m.host.Driver().Snapshot().NextBackend != "beep" || m.player.Error.Visible || cfg.PlaybackBackend != "mpv" {
		t.Fatal("explicit backend must override preference without rewriting it")
	}
}
func TestStartupWithMPV(t *testing.T) {
	if os.Getenv("TEST_MPV") == "" {
		t.Skip("set TEST_MPV=1 with mpv on PATH")
	}
	t.Setenv("TERM_PROGRAM", "")
	cfg := config.DefaultConfig()
	cfg.PlaybackBackend = "mpv"
	m := New("", &cfg, false, 0, 0, BackendOverride{})
	defer m.Close()
	if s := m.host.Driver().Snapshot(); s.NextBackend != "mpv" || s.HasTrack || m.player.Error.Visible {
		t.Fatal("saved mpv selection was not applied to idle engine")
	}
}

func TestMPVPathOutsidePATH(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("TERM_PROGRAM", "")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	missing := exe + ".missing"
	for _, tc := range []struct{ name, saved, override, want string }{
		{"saved", exe, "", "mpv"},
		{"session", missing, exe, "mpv"},
		{"missing override", exe, missing, "beep"},
		{"relative", "./mpv", "", "beep"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.PlaybackBackend, cfg.MPVPath = "mpv", tc.saved
			m := New("", &cfg, false, 0, 0, BackendOverride{MPVPath: tc.override})
			defer m.Close()
			if m.host.Driver().Snapshot().NextBackend != tc.want || m.player.Error.Visible != (tc.want == "beep") || cfg.MPVPath != tc.saved || cfg.PlaybackBackend != "mpv" {
				t.Fatalf("wrong backend or saved setting: %s", m.player.Error.Message)
			}
		})
	}
}

func TestMPDSelectionNeverFallsBackToLocalOutput(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "")
	for _, address := range []string{config.DefaultMPDAddress, "invalid"} {
		t.Run(address, func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.PlaybackBackend = catalog.MPD
			cfg.MPD.Address = address
			m := New("", &cfg, false, 0, 0, BackendOverride{})
			defer m.Close()
			s := m.host.Driver().Snapshot()
			if s.NextBackend != "mpd" || s.HasTrack || m.player.Error.Visible != (address == "invalid") {
				t.Fatalf("backend %q, message %q", s.NextBackend, m.player.Error.Message)
			}
		})
	}
}
