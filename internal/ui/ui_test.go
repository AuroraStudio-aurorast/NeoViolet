package ui

import (
	"image"
	"testing"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

// mockPlayer implements playback.Player for testing.
type mockPlayer struct {
	path        string
	playing     bool
	volume      float64
	position    time.Duration
	duration    time.Duration
	seekCalled  bool
	lastSeekPos time.Duration
	playCalled  bool
	pauseCalled bool
	closeCalled bool
}

func (m *mockPlayer) PlaybackEnd() (bool, error) { return false, nil }
func (m *mockPlayer) Play() error                { m.playing = true; m.playCalled = true; return nil }
func (m *mockPlayer) Pause()                     { m.playing = false; m.pauseCalled = true }
func (m *mockPlayer) Seek(pos time.Duration) error {
	m.seekCalled = true
	m.lastSeekPos = pos
	m.position = pos
	return nil
}
func (m *mockPlayer) SetVolume(vol float64)   { m.volume = vol }
func (m *mockPlayer) IsPlaying() bool         { return m.playing }
func (m *mockPlayer) Duration() time.Duration { return m.duration }
func (m *mockPlayer) Position() time.Duration { return m.position }
func (m *mockPlayer) Close() error            { m.closeCalled = true; return nil }
func (m *mockPlayer) Path() string            { return m.path }
func (m *mockPlayer) Title() string           { return "" }
func (m *mockPlayer) Artist() string          { return "" }
func (m *mockPlayer) Album() string           { return "" }
func (m *mockPlayer) CoverImage() image.Image { return nil }

func TestAudioState_SeekRelative(t *testing.T) {
	mp := &mockPlayer{position: 60 * time.Second, duration: 120 * time.Second}
	a := &AudioState{Session: playback.Session{Player: mp, Duration: 120 * time.Second}}

	got := a.SeekRelative(30 * time.Second)

	if got != 90*time.Second {
		t.Errorf("SeekRelative = %v, want 90s", got)
	}
	if !mp.seekCalled || mp.lastSeekPos != 90*time.Second {
		t.Errorf("Player.Seek not called with 90s")
	}
}

func TestAudioState_SeekRelative_ClampNeg(t *testing.T) {
	mp := &mockPlayer{position: 10 * time.Second, duration: 120 * time.Second}
	a := &AudioState{Session: playback.Session{Player: mp, Duration: 120 * time.Second}}

	got := a.SeekRelative(-30 * time.Second)

	if got != 0 {
		t.Errorf("SeekRelative = %v, want 0", got)
	}
}

func TestAudioState_SeekRelative_ClampOver(t *testing.T) {
	mp := &mockPlayer{position: 110 * time.Second, duration: 120 * time.Second}
	a := &AudioState{Session: playback.Session{Player: mp, Duration: 120 * time.Second}}

	got := a.SeekRelative(30 * time.Second)

	if got != 120*time.Second {
		t.Errorf("SeekRelative = %v, want 120s", got)
	}
}

func TestAudioState_SeekRelative_NilPlayer(t *testing.T) {
	a := &AudioState{}
	got := a.SeekRelative(10 * time.Second)
	if got != 0 {
		t.Errorf("SeekRelative = %v, want 0", got)
	}
}

func TestAudioState_TogglePlayback(t *testing.T) {
	mp := &mockPlayer{playing: true}
	a := &AudioState{Session: playback.Session{Player: mp}}

	a.TogglePlayback()
	if mp.playing || a.IsPlaying {
		t.Error("expected playing=false after toggle")
	}

	a.TogglePlayback()
	if !mp.playing || !a.IsPlaying {
		t.Error("expected playing=true after toggle again")
	}
}

func TestAudioState_TogglePlayback_NilPlayer(_ *testing.T) {
	a := &AudioState{}
	a.TogglePlayback() // should not panic
}

func TestAudioState_UpdateLyricIndex(t *testing.T) {
	ld := &lyrics.Data{
		Lines: []lyrics.LyricLine{
			{Time: 1000 * time.Millisecond, Text: "line one"},
			{Time: 3000 * time.Millisecond, Text: "line two"},
		},
	}
	a := &AudioState{Lyrics: ld, Session: playback.Session{Elapsed: 2000 * time.Millisecond}}

	a.UpdateLyricIndex()

	if a.LyricIndex != 0 {
		t.Errorf("LyricIndex = %d, want 0", a.LyricIndex)
	}
}

func TestAudioState_UpdateLyricIndex_Nil(t *testing.T) {
	a := &AudioState{}
	a.UpdateLyricIndex() // should not panic

	if a.LyricIndex != -1 {
		t.Errorf("LyricIndex = %d, want -1", a.LyricIndex)
	}
}

func TestAudioState_AdvanceLyricScroll_Nil(_ *testing.T) {
	a := &AudioState{}
	a.AdvanceLyricScroll(6, 80) // should not panic
}

func TestMessageState_Tick_Empty(t *testing.T) {
	e := &MessageState{Visible: true}
	e.Tick() // Timer = 0, no decrement
	if !e.Visible {
		t.Error("Visible should remain true when Timer is 0")
	}
}
