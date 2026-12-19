package ui

import (
	"context"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/ipc"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics/engine"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics/fetch"
)

func newFetchTestModel() *Model {
	cfg := config.DefaultConfig()
	m := newTestModel("", &cfg)
	mountPlayer(m, &mockPlayer{})
	m.Audio.CurrentSong, m.Audio.Artist = "Shelter", "Porter Robinson"
	m.Audio.Duration = 219 * time.Second
	setTestLyrics(m, &lyrics.Data{Format: "lrclib"}, nil)
	return m
}

func setTestLyrics(m *Model, data *lyrics.Data, err error) {
	m.lyricSession = engine.NewSession(func(context.Context, fetch.TrackMeta, fetch.Opts) (*lyrics.Data, error) { return data, err }, nil)
}

// Drive the real local worker and return any scheduled fallback.
func automaticLyrics(m *Model, path string) tea.Cmd {
	cmd := m.loadTrackLyrics(path, "")
	_, next := m.Update(cmd())
	return next
}

func TestMaybeFetchLyricsPreconditions(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Model)
		want   bool
	}{
		{"all satisfied", func(_ *Model) {}, true},
		{"fetch disabled", func(m *Model) {
			m.Config.Lyrics.Fetch.Enabled = false
		}, false},
		{"no online entry", func(m *Model) {
			m.Config.Lyrics.FormatPriority = []string{"embedded", "lrc"}
		}, false},
		{"unknown artist", func(m *Model) {
			m.Audio.Artist = "Unknown Artist"
		}, false},
		{"synthetic format", func(m *Model) {
			m.Audio.CurrentSong = "song.mid"
			m.Audio.Artist = "Porter Robinson"
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newFetchTestModel()
			tt.mutate(m)
			path := "/music/Shelter.mp3"
			if m.Audio.CurrentSong == "song.mid" {
				path = "/music/song.mid"
			}
			got := automaticLyrics(m, path) != nil
			if got != tt.want {
				t.Errorf("maybeFetchLyrics() cmd = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMaybeFetchLyricsCacheGating(t *testing.T) {
	m := newFetchTestModel()
	setTestLyrics(m, nil, fetch.ErrNotFound)
	cmd := automaticLyrics(m, "song.mp3")
	_, _ = m.Update(cmd())
	if m.LyricsFetching || automaticLyrics(m, "song.mp3") != nil {
		t.Fatal("negative cache did not suppress fallback")
	}
	m.invalidateLyricRequests()
	if automaticLyrics(m, "song.mp3") == nil {
		t.Fatal("invalidation retained a negative entry")
	}
}

func TestMaybeFetchLyricsRateLimitGate(t *testing.T) {
	m := newFetchTestModel()

	// Point the rate limit state at a writable temp dir.
	rl, err := fetch.LoadRateLimit(t.TempDir())
	if err != nil {
		t.Fatalf("LoadRateLimit: %v", err)
	}
	m.lyricSession = engine.NewSession(nil, rl)

	if err := rl.SetRateLimited(config.DefaultBaseURL, time.Hour); err != nil {
		t.Fatalf("SetRateLimited: %v", err)
	}
	if cmd := automaticLyrics(m, "/music/Shelter.mp3"); cmd != nil {
		t.Error("maybeFetchLyrics() during cooldown = cmd, want nil")
	}
}

func TestHandleFetchLyricsResultStale(t *testing.T) {
	m := newFetchTestModel()
	result := m.fetchLyricsManual()()
	m.Audio.CurrentSong = "Other"
	_, _ = m.Update(result)
	if m.Audio.Lyrics != nil || !m.LyricsFetching {
		t.Fatal("stale result affected current track")
	}
}

func TestHandleFetchLyricsResultMount(t *testing.T) {
	m := newFetchTestModel()
	data := &lyrics.Data{Format: "lrclib", Path: "lrclib://1"}
	setTestLyrics(m, data, nil)
	_, _ = m.Update(m.fetchLyricsManual()())
	if m.Audio.Lyrics != data || !m.Audio.ShowLyrics || m.LyricsFetching {
		t.Fatal("online result did not mount")
	}
}

func TestFetchLyricsManual(t *testing.T) {
	m := newFetchTestModel()
	setTestLyrics(m, nil, fetch.ErrNotFound)
	_, _ = m.Update(automaticLyrics(m, "song.mp3")())
	if m.LyricsFetching || automaticLyrics(m, "song.mp3") != nil {
		t.Fatal("negative result was not cached")
	}
	if cmd := m.fetchLyricsManual(); cmd == nil || !m.LyricsFetching {
		t.Fatal("manual fetch did not retry a negative result")
	}
}

func TestFetchLyricsManualCooldown(t *testing.T) {
	m := newFetchTestModel()

	rl, err := fetch.LoadRateLimit(t.TempDir())
	if err != nil {
		t.Fatalf("LoadRateLimit: %v", err)
	}
	m.lyricSession = engine.NewSession(nil, rl)
	if err := rl.SetRateLimited(config.DefaultBaseURL, time.Hour); err != nil {
		t.Fatalf("SetRateLimited: %v", err)
	}

	if cmd := m.fetchLyricsManual(); cmd != nil {
		t.Error("fetchLyricsManual() during cooldown = cmd, want nil")
	}
	if m.Error.Message == "" {
		t.Error("cooldown should set an error message with remaining time")
	}
}

func TestFetchLyricsManualMissingMetadata(t *testing.T) {
	m := newFetchTestModel()
	m.Audio.CurrentSong = ""
	m.Audio.Artist = "Unknown Artist"

	if cmd := m.fetchLyricsManual(); cmd != nil {
		t.Error("fetchLyricsManual() without metadata = cmd, want nil")
	}
	if m.Error.Message == "" {
		t.Error("missing metadata should set an error message")
	}
}

func TestShortDur(t *testing.T) {
	tests := []struct {
		in   time.Duration
		want string
	}{
		{45 * time.Second, "45s"},
		{3*time.Minute + 12*time.Second, "3m 12s"},
		{0, "0s"},
	}
	for _, tt := range tests {
		if got := shortDur(tt.in); got != tt.want {
			t.Errorf("shortDur(%v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func buildLyricLinesJSON(data *lyrics.Data, elapsed time.Duration) []ipc.LyricLineJSON {
	return lyricWindowJSON(data, lyrics.NewTimeline(data, ""), elapsed)
}

func TestLyricsReplayAndGenerationIsolation(t *testing.T) {
	m := newFetchTestModel()
	m.Audio.CurrentSong, m.Audio.Artist = "song", "artist"
	m.activeGeneration = 12
	data := &lyrics.Data{Lines: []lyrics.LyricLine{{Text: "current", Agent: "a"}, {Text: "duet", Agent: "b"}}}
	setTestLyrics(m, data, nil)
	_, _ = m.Update(automaticLyrics(m, "song.mp3")())
	m.Audio.Lyrics = nil
	if cmd := automaticLyrics(m, "song.mp3"); cmd != nil || m.Audio.Lyrics != data || m.LyricsFetching {
		t.Fatal("session hit not mounted immediately")
	}
	_, _ = executeLrcCommand(m, []string{"lrc", "agent", "a"})
	if len(m.Audio.ActiveLyricLines) != 1 || len(lyricWindowJSON(data, m.Audio.lyricTimeline(), 0)) != 2 {
		t.Fatal("TUI filter affected desktop overlay")
	}
	setTestLyrics(m, &lyrics.Data{}, nil)
	result := m.fetchLyricsManual()()
	m.activeGeneration++
	_, _ = m.Update(result)
	if m.Audio.Lyrics != data {
		t.Fatal("stale same-signature worker changed song")
	}
}

func TestLyricsCancelBeforeWorkerStarts(t *testing.T) {
	m := newFetchTestModel()
	m.Audio.CurrentSong, m.Audio.Artist = "song", "artist"
	cmd := automaticLyrics(m, "song.mp3")
	if cmd == nil {
		t.Fatal("missing fetch command")
	}
	m.cancelLyricRequest()
	_, _ = m.Update(cmd())
	if m.Audio.Lyrics != nil || m.LyricsFetching {
		t.Fatal("canceled request affected playback")
	}
}

func TestLyricsSparseDesktopWindowUsesOriginalBoundaries(t *testing.T) {
	d := &lyrics.Data{Lines: []lyrics.LyricLine{
		{Time: time.Second, End: 20 * time.Second, Text: "sustain"},
		{Time: time.Second, Text: "short"},
		{Time: 2 * time.Second, Text: "repeated"},
		{Time: 3 * time.Second, Text: "repeated"},
		{Time: 4 * time.Second, Text: "repeated"},
	}}
	got := buildLyricLinesJSON(d, 4*time.Second)
	if len(got) != 3 || got[1].End != 2 {
		t.Fatalf("implicit end lost: %+v", got)
	}
	a, b := got[2], got[2]
	b.Time++
	if lyricSig([]ipc.LyricLineJSON{a}, -1) == lyricSig([]ipc.LyricLineJSON{b}, -1) {
		t.Fatal("identical text hid a timing change")
	}
}
