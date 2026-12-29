package ui

import (
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

func testMPVExecutable(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "本地 mpv.exe")
	if err := os.WriteFile(path, []byte("test fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	// #nosec G302 -- owner execute permission for a private picker fixture.
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMPVPathSettingAndSwitchWithoutPATH(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	m := wiredSettingsModel(t)
	defer m.Close()
	file := settingIndex(m, "mpv executable")
	choice := settingIndex(m, "Playback backend")
	if file < 0 || choice < 0 {
		t.Fatal("missing backend settings")
	}
	path := testMPVExecutable(t)
	m.pages.cursors[3] = file
	m.ipcSettingsPicker = true
	browserResult(t, m, m.openFilePicker(settingFilePurpose("mpv_path"), file, filepath.Dir(path)))
	if b := m.pages.browser; b == nil || b.purpose != "mpv_binary" || len(b.entries) != 1 || b.entries[0].path != path {
		t.Fatal("mpv executable unavailable in browser")
	}
	browserResult(t, m, pageKey(m, tea.KeyEnter, ""))
	if m.Config.MPVPath != "" || m.pages.draft.MPVPath != path || m.pages.draft.GUI.NeovioletPath != "" {
		t.Fatal("picker did not isolate mpv preference")
	}
	if err := m.pages.setDraftField(choice, "mpv"); err != nil {
		t.Fatal(err)
	}
	completeSettingsCmd(t, m, m.saveSettings(false))
	disk, err := config.Load()
	if err != nil || disk.MPVPath != path || disk.PlaybackBackend != "mpv" || m.Audio.NextBackend != "mpv" {
		t.Fatalf("save: %v %s", err, m.Error.Message)
	}
	backendCommand(t, m, "backend beep")
	backendCommand(t, m, "backend mpv")
	if m.Audio.NextBackend != "mpv" || m.Error.Visible {
		t.Fatal(m.Error.Message)
	}
	second := testMPVExecutable(t)
	if err := m.pages.setDraftField(file, second); err != nil {
		t.Fatal(err)
	}
	var applied string
	core(m).Resolve = func(_ string, executable string) (playback.PlayerFactory, error) {
		applied = executable
		return core(m).Factory, nil
	}
	completeSettingsCmd(t, m, m.saveSettings(false))
	if m.Config.MPVPath != second || applied != second {
		t.Fatal("changing only the path did not refresh mpv")
	}
	m.pages.cursors[3] = file
	pageKey(m, 'x', "x")
	if m.pages.draft.MPVPath != "" || m.Config.MPVPath != second {
		t.Fatal("clear bypassed draft")
	}
}

func TestMPVPathValidationOnSave(t *testing.T) {
	m := wiredSettingsModel(t)
	defer m.Close()
	index := settingIndex(m, "mpv executable")
	if err := m.pages.setDraftField(index, "./mpv"); err == nil {
		t.Fatal("accepted relative path")
	}
	path := testMPVExecutable(t)
	if err := m.pages.setDraftField(index, path); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	completeSettingsCmd(t, m, m.saveSettings(false))
	if !m.pages.dirty || !m.Error.Visible || m.Config.MPVPath != "" {
		t.Fatal("stale executable was saved")
	}
}
