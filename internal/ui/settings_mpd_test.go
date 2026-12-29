package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
)

func TestMPDSettingsSaveForNextStart(t *testing.T) {
	m := wiredSettingsModel(t)
	i := settingIndex(m, "Playback backend")
	if i < 0 || m.pages.settings[i].group != 3 || m.pages.settings[i].value != "beep" {
		t.Fatal("missing default playback backend in Playback Engines")
	}
	m.pages.cursors[3] = i
	pageKey(m, tea.KeyEnter, "")
	pageKey(m, tea.KeyEnter, "")
	want := config.MPDConfig{Address: "music.local:6601", Partition: "Living room", MusicDir: t.TempDir()}
	editRealSetting(t, m, "MPD address (restart)", want.Address)
	editRealSetting(t, m, "MPD partition (restart)", want.Partition)
	editRealSetting(t, m, "MPD music folder (restart)", want.MusicDir)
	if m.Config.PlaybackBackend != "beep" || m.Config.MPD != config.DefaultConfig().MPD {
		t.Fatal("unsaved MPD settings changed live preferences")
	}
	completeSettingsCmd(t, m, pageKey(m, 's', "s"))
	if !strings.Contains(m.Info.Message, "Restart NeoViolet") {
		t.Fatalf("missing restart notice: %q", m.Info.Message)
	}
	loaded, err := config.Load()
	if err != nil || loaded.PlaybackBackend != "mpd" || loaded.MPD != want {
		t.Fatalf("MPD settings did not survive save: %+v %v", loaded, err)
	}
	editRealSetting(t, m, "MPD partition (restart)", "")
	editRealSetting(t, m, "MPD music folder (restart)", "")
	if m.pages.draft.MPD.Partition != "" || m.pages.draft.MPD.MusicDir != "" {
		t.Fatal("could not clear optional MPD settings")
	}
}

func TestMPDSettingsRejectInvalidDraft(t *testing.T) {
	m := wiredSettingsModel(t)
	for label, value := range map[string]string{
		"Playback backend":           "unknown",
		"MPD address (restart)":      "secret@host:6600",
		"MPD partition (restart)":    "one\ntwo",
		"MPD music folder (restart)": "relative",
	} {
		i := settingIndex(m, label)
		if i < 0 || m.pages.setDraftField(i, value) == nil || m.pages.dirty {
			t.Errorf("%s did not reject invalid input", label)
		}
	}
}
