package ui

import (
	"testing"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/ipc"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics/fetch"
)

func newFetchTestModel() *Model {
	cfg := config.DefaultConfig()
	m := newTestModel("", &cfg)
	m.fetchCache = fetch.NewCache()
	m.fetchRateLimit = fetch.NewRateLimit()
	return m
}

func TestMaybeFetchLyricsPreconditions(t *testing.T) {
	m := newFetchTestModel()
	m.Audio.CurrentSong = "Shelter"
	m.Audio.Artist = "Porter Robinson"
	m.Audio.Duration = 219 * time.Second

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
			m.Audio.CurrentSong = "Shelter"
			m.Audio.Artist = "Porter Robinson"
			m.Audio.Duration = 219 * time.Second
			tt.mutate(m)
			path := "/music/Shelter.mp3"
			if m.Audio.CurrentSong == "song.mid" {
				path = "/music/song.mid"
			}
			got := m.maybeFetchLyrics(path) != nil
			if got != tt.want {
				t.Errorf("maybeFetchLyrics() cmd = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMaybeFetchLyricsCacheGating(t *testing.T) {
	m := newFetchTestModel()
	m.Audio.CurrentSong = "Shelter"
	m.Audio.Artist = "Porter Robinson"
	m.Audio.Duration = 219 * time.Second
	sig := m.currentSig()

	// negative cache blocks the request
	m.fetchCache.Store(sig, fetch.CacheNotFound, nil)
	if cmd := m.maybeFetchLyrics("/music/Shelter.mp3"); cmd != nil {
		t.Error("maybeFetchLyrics() with negative cache = cmd, want nil")
	}

	// pending blocks duplicate requests
	m.fetchCache.Clear(sig)
	m.fetchCache.Store(sig, fetch.CachePending, nil)
	if cmd := m.maybeFetchLyrics("/music/Shelter.mp3"); cmd != nil {
		t.Error("maybeFetchLyrics() with pending = cmd, want nil")
	}

	// after clear it fetches again
	m.fetchCache.Clear(sig)
	if cmd := m.maybeFetchLyrics("/music/Shelter.mp3"); cmd == nil {
		t.Error("maybeFetchLyrics() after clear = nil, want cmd")
	}
}

func TestMaybeFetchLyricsRateLimitGate(t *testing.T) {
	m := newFetchTestModel()
	m.Audio.CurrentSong = "Shelter"
	m.Audio.Artist = "Porter Robinson"
	m.Audio.Duration = 219 * time.Second

	// Point the rate limit state at a writable temp dir.
	rl, err := fetch.LoadRateLimit(t.TempDir())
	if err != nil {
		t.Fatalf("LoadRateLimit: %v", err)
	}
	m.fetchRateLimit = rl

	if err := rl.SetRateLimited(config.DefaultBaseURL, time.Hour); err != nil {
		t.Fatalf("SetRateLimited: %v", err)
	}
	if cmd := m.maybeFetchLyrics("/music/Shelter.mp3"); cmd != nil {
		t.Error("maybeFetchLyrics() during cooldown = cmd, want nil")
	}
}

func TestHandleFetchLyricsResultStale(t *testing.T) {
	m := newFetchTestModel()
	m.Audio.CurrentSong = "Shelter"
	m.Audio.Artist = "Porter Robinson"
	m.Audio.Duration = 219 * time.Second
	m.LyricsFetching = true

	// result for a different track must not mount or clear the indicator
	other := fetch.Sign("Other Song", "Other Artist", "", 100)
	_, _ = handleFetchLyricsResult(m, FetchLyricsResultMsg{
		Data: &lyrics.Data{Format: "lrclib"},
		Sig:  other,
	})
	if m.Audio.Lyrics != nil {
		t.Error("stale result mounted lyrics")
	}
	if !m.LyricsFetching {
		t.Error("stale result cleared LyricsFetching")
	}
}

func TestHandleFetchLyricsResultMount(t *testing.T) {
	m := newFetchTestModel()
	m.Audio.CurrentSong = "Shelter"
	m.Audio.Artist = "Porter Robinson"
	m.Audio.Duration = 219 * time.Second
	m.LyricsFetching = true

	data := &lyrics.Data{Format: "lrclib", Path: "lrclib://1"}
	_, _ = handleFetchLyricsResult(m, FetchLyricsResultMsg{Data: data, Sig: m.currentSig()})
	if m.Audio.Lyrics != data {
		t.Error("result did not mount lyrics")
	}
	if !m.Audio.ShowLyrics {
		t.Error("ShowLyrics not set")
	}
	if m.LyricsFetching {
		t.Error("LyricsFetching not cleared after result")
	}
}

func TestHandleFetchLyricsResultError(t *testing.T) {
	m := newFetchTestModel()
	m.Audio.CurrentSong = "Shelter"
	m.Audio.Artist = "Porter Robinson"
	m.Audio.Duration = 219 * time.Second
	m.LyricsFetching = true
	sig := m.currentSig()

	// FetchLyrics stores the negative result itself; the handler must not
	// clear it, only drop the display and the fetching indicator.
	m.fetchCache.Store(sig, fetch.CacheNotFound, nil)
	_, _ = handleFetchLyricsResult(m, FetchLyricsResultMsg{Err: fetch.ErrNotFound, Sig: sig})
	if m.LyricsFetching {
		t.Error("LyricsFetching not cleared on error")
	}
	if _, _, ok := m.fetchCache.Lookup(sig); !ok {
		t.Error("negative cache entry cleared")
	}
}

func TestFetchLyricsManual(t *testing.T) {
	m := newFetchTestModel()
	m.Audio.CurrentSong = "Shelter"
	m.Audio.Artist = "Porter Robinson"
	m.Audio.Duration = 219 * time.Second

	// negative cache present: manual fetch must bypass it
	sig := m.currentSig()
	m.fetchCache.Store(sig, fetch.CacheNotFound, nil)

	cmd := m.fetchLyricsManual()
	if cmd == nil {
		t.Fatal("fetchLyricsManual() = nil, want cmd")
	}
	if !m.LyricsFetching {
		t.Error("LyricsFetching not set")
	}
	if _, _, ok := m.fetchCache.Lookup(sig); !ok {
		t.Error("pending marker not stored")
	}
}

func TestFetchLyricsManualCooldown(t *testing.T) {
	m := newFetchTestModel()
	m.Audio.CurrentSong = "Shelter"
	m.Audio.Artist = "Porter Robinson"
	m.Audio.Duration = 219 * time.Second

	rl, err := fetch.LoadRateLimit(t.TempDir())
	if err != nil {
		t.Fatalf("LoadRateLimit: %v", err)
	}
	m.fetchRateLimit = rl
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
	sig := m.currentSig()
	m.fetchCache.Store(sig, fetch.CacheFound, data)
	if cmd := m.maybeFetchLyrics("song.mp3"); cmd != nil || m.Audio.Lyrics != data || m.LyricsFetching {
		t.Fatal("session hit not mounted immediately")
	}
	_, _ = executeLrcCommand(m, []string{"lrc", "agent", "a"})
	if len(m.Audio.ActiveLyricLines) != 1 || len(lyricWindowJSON(data, m.Audio.lyricTimeline(), 0)) != 2 {
		t.Fatal("TUI filter affected desktop overlay")
	}
	_, _ = handleFetchLyricsResult(m, FetchLyricsResultMsg{Generation: 11, Revision: m.settingsLyricsRevision, Sig: sig, Data: &lyrics.Data{}})
	if m.Audio.Lyrics != data {
		t.Fatal("stale same-signature worker changed song")
	}
}

func TestLyricsCancelBeforeWorkerStarts(t *testing.T) {
	m := newFetchTestModel()
	m.Audio.CurrentSong, m.Audio.Artist = "song", "artist"
	cmd := m.maybeFetchLyrics("song.mp3")
	if cmd == nil {
		t.Fatal("missing fetch command")
	}
	m.cancelLyricRequest()
	if _, _, ok := m.fetchCache.Lookup(m.currentSig()); ok {
		t.Fatal("cancellation left pending marker")
	}
	result := cmd().(FetchLyricsResultMsg)
	if result.Err == nil {
		t.Fatal("obsolete lookup ran")
	}
	_, _ = handleFetchLyricsResult(m, result)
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
