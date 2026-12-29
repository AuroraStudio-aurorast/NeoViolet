package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

func backendCommand(t *testing.T, m *Model, text string) tea.Cmd {
	t.Helper()
	cmd, ok := commandLookup("backend")
	if !ok {
		t.Fatal("backend missing from commands")
	}
	inv, _ := parseInvocation(text)
	_, work := cmd.Run(m, inv)
	return work
}
func TestBackendCommandPreservesPresentation(t *testing.T) {
	m := wiredSettingsModel(t)
	defer m.Close()
	m.Config.Lyrics.Enabled = false
	m.Config.TrackSwitchMode = config.TrackSwitchImmediate
	old, next := &candidatePlayer{}, &candidatePlayer{}
	old.duration, next.duration = time.Minute, time.Minute
	c := core(m)
	c.Factory = func(playback.Options) playback.LoadablePlayer { return old }
	c.Resolve = func(string, string) (playback.PlayerFactory, error) {
		return func(playback.Options) playback.LoadablePlayer { return next }, nil
	}
	_, load := dispatcherModel(t, m, LoadTrackMsg{Path: "song.wav"})
	deliver(m, load())
	data := &lyrics.Data{Format: "lrc"}
	m.Audio.Lyrics = data
	id, entry := m.activeGeneration, m.session.Current
	backendCommand(t, m, "backend")
	if !strings.Contains(m.Info.Message, "beep") {
		t.Fatal(m.Info.Message)
	}
	work := backendCommand(t, m, "backend mpv")
	if work == nil || !m.Loading || old.closeCalled || !old.playing {
		t.Fatal("preparation interrupted current playback")
	}
	result := work()
	m.togglePlayback()
	m.seek(11*time.Second, false)
	deliver(m, result)
	if m.Loading || !old.closeCalled || next.playing || next.position != 11*time.Second || m.Audio.Backend != "mpv" || m.Audio.Lyrics != data || m.activeGeneration != id || m.session.Current != entry || m.Config.PlaybackBackend != "beep" {
		t.Fatalf("handoff lost state: %+v", m.Audio.Snapshot)
	}
}

func TestBackendUnavailablePreservesDraftAndPlayback(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	m := wiredSettingsModel(t)
	defer m.Close()
	current := &mockPlayer{playing: true}
	mountPlayer(m, current)
	for _, cmd := range []string{"backend other", "backend mpv", "backend mpv extra"} {
		m.Error.Visible = false
		if backendCommand(t, m, cmd) != nil || !m.Error.Visible || m.Loading || current.closeCalled || !current.playing {
			t.Fatalf("invalid command %q disturbed playback", cmd)
		}
	}
	i := settingIndex(m, "Playback backend")
	if i < 0 {
		t.Fatal("missing playback setting")
	}
	if err := m.pages.setDraftField(i, "mpv"); err != nil {
		t.Fatal(err)
	}
	completeSettingsCmd(t, m, m.saveSettings(false))
	if !m.pages.dirty || !m.Error.Visible || !strings.Contains(m.Error.Message, "mpv") || m.Config.PlaybackBackend != "beep" {
		t.Fatal("invalid setting must retain the draft")
	}
}

func TestSettingsBackendNextLoad(t *testing.T) {
	m := wiredSettingsModel(t)
	defer m.Close()
	current := &mockPlayer{playing: true}
	mountPlayer(m, current)
	c := core(m)
	c.Resolve = func(string, string) (playback.PlayerFactory, error) {
		return func(playback.Options) playback.LoadablePlayer {
			return &candidatePlayer{mockPlayer: mockPlayer{duration: time.Minute}}
		}, nil
	}
	i := settingIndex(m, "Playback backend")
	if i < 0 {
		t.Fatal("missing backend setting")
	}
	for _, name := range []string{"mpv", "beep"} {
		if err := m.pages.setDraftField(i, name); err != nil {
			t.Fatal(err)
		}
		completeSettingsCmd(t, m, m.saveSettings(false))
		disk, err := config.Load()
		if err != nil || disk.PlaybackBackend != name || c.Backend != name || m.Config.PlaybackBackend != name || c.Player != current || current.closeCalled || !current.playing {
			t.Fatalf("saved choice %s was not deferred: %v", name, err)
		}
	}
}

func TestRealBackendHandoff(t *testing.T) {
	if os.Getenv("TEST_MPV") == "" || os.Getenv("TEST_AUDIO") == "" {
		t.Skip("set TEST_MPV=1 and TEST_AUDIO=1 with audio output available")
	}
	m := wiredSettingsModel(t)
	defer m.Close()
	m.Audio.Volume = 0
	m.Config.Lyrics.Enabled = false
	path := filepath.Join("..", "..", "testdata", "test_opus.opus")
	_, load := dispatcherModel(t, m, LoadTrackMsg{Path: path})
	deliver(m, load())
	if !m.Audio.IsPlaying {
		t.Fatal(m.Error.Message)
	}
	m.togglePlayback()
	m.seek(time.Second, false)
	id := m.activeGeneration
	for _, name := range []string{"mpv", "beep"} {
		work := backendCommand(t, m, "backend "+name)
		if work == nil {
			t.Fatalf("no handoff to %s: %s", name, m.Error.Message)
		}
		deliver(m, work())
		if m.Audio.Backend != name || m.Audio.Path != path || m.Audio.IsPlaying || m.Audio.Elapsed < 900*time.Millisecond || m.Audio.Elapsed > 1100*time.Millisecond || m.activeGeneration != id {
			t.Fatalf("handoff to %s: %+v %s", name, m.Audio.Snapshot, m.Error.Message)
		}
		m.togglePlayback()
		if !m.Audio.IsPlaying {
			t.Fatalf("resume on %s failed: %s", name, m.Error.Message)
		}
		m.togglePlayback()
	}
}
