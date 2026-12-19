package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/format"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/ipc"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/logger"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics/engine"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics/fetch"
)

func (m *Model) lyricRequest(path string, mode engine.Mode, preferred string) engine.Request {
	return engine.Request{Path: path, Mode: mode, Preferred: preferred, Priority: slices.Clone(m.Config.Lyrics.FormatPriority),
		Generation: m.activeGeneration, OnlineEnabled: m.Config.Lyrics.Fetch.Enabled, Synthetic: format.IsSyntheticFormat(filepath.Ext(path)),
		Track: fetch.TrackMeta{Title: m.Audio.CurrentSong, Artist: m.Audio.Artist, Album: m.Audio.Album, Duration: m.Audio.Duration.Seconds()}}
}

func (m *Model) mountLyrics(data *lyrics.Data) {
	m.Audio.Lyrics = data
	m.Audio.AgentFilter = ""
	m.Audio.LyricIndex = -1
	m.Audio.ShowLyrics = true
	m.Audio.LastSentLyricSig = ""
	m.Audio.UpdateLyricIndex()
}

func (m *Model) loadTrackLyrics(path, preferred string) tea.Cmd {
	return m.localLyrics(m.lyricRequest(path, engine.Automatic, preferred))
}

func (m *Model) maybeFetchLyrics(path string) tea.Cmd {
	return m.onlineLyrics(m.lyricRequest(path, engine.Automatic, ""))
}

func (m *Model) fetchLyricsManual() tea.Cmd {
	m.invalidateLyricRequests()
	return m.onlineLyrics(m.lyricRequest("", engine.OnlineOnly, ""))
}

func (m *Model) onlineLyrics(r engine.Request) tea.Cmd {
	cfg := m.Config.Lyrics.Fetch
	base := effectiveBaseURL(cfg.BaseURL)
	resolver := engine.Resolver{Provider: fetch.Lyrics, Options: fetch.Opts{
		BaseURL: base, Timeout: time.Duration(cfg.Timeout) * time.Second, InsecureTLS: cfg.InsecureTLS, Basic: cfg.Security == "basic", Cache: m.fetchCache, RateLimit: m.fetchRateLimit,
	}}
	data, lookup, err := resolver.Online(r)
	if err != nil && r.Mode != engine.Automatic {
		if errors.Is(err, fetch.ErrRateLimited) {
			m.Error.Set(fmt.Sprintf("Rate limited, retry in %s", shortDur(m.fetchRateLimit.Remaining(base))), m.Config.Error.Duration)
		} else {
			m.Error.Set(fmt.Sprintf("Cannot fetch online lyrics: %v", err), m.Config.Error.Duration)
		}
	}
	if data != nil {
		m.mountLyrics(data)
	}
	if lookup == nil {
		return nil
	}
	if r.Mode == engine.Refresh {
		m.Info.Set("Refreshing lyrics", m.Config.Error.Duration)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cache := m.fetchCache
	m.cancelLyrics = func() { cancel(); cache.CancelPending(r.Signature(), r.Generation) }
	revision := m.settingsLyricsRevision
	m.LyricsFetching = true
	return func() tea.Msg {
		defer cancel()
		result, err := lookup(ctx)
		return FetchLyricsResultMsg{Data: result, Err: err, Sig: r.Signature(), Generation: r.Generation, Revision: revision}
	}
}

// handleFetchLyricsResult mounts fetched lyrics, guarding against stale
// results from a superseded track switch.
func handleFetchLyricsResult(m *Model, msg FetchLyricsResultMsg) (tea.Model, tea.Cmd) {
	if m.exiting || msg.Generation != m.activeGeneration || msg.Revision != m.settingsLyricsRevision || msg.Sig != m.currentSig() {
		return m, nil
	}
	m.cancelLyrics = nil
	if msg.Err != nil {
		switch {
		case errors.Is(msg.Err, engine.ErrClearCache):
			m.Info.Visible = false
			m.Error.Set(msg.Err.Error(), m.Config.Error.Duration)
		case errors.Is(msg.Err, fetch.ErrOffline):
			logger.Debug("lyrics fetch offline, skipped")
		case errors.Is(msg.Err, fetch.ErrRateLimited):
			logger.Warn("lyrics fetch rate limited")
		default:
			logger.Debug("lyrics fetch failed", "err", msg.Err)
		}
		m.LyricsFetching = false
		return m, nil
	}
	m.LyricsFetching = false
	if msg.Data != nil {
		m.mountLyrics(msg.Data)
	}
	return m, nil
}

// currentSig returns the normalized signature of the current track.
func (m *Model) currentSig() string {
	return fetch.Sign(m.Audio.CurrentSong, m.Audio.Artist, m.Audio.Album, m.Audio.Duration.Seconds())
}

// effectiveBaseURL returns the configured provider URL or the default.
func effectiveBaseURL(cfgBase string) string {
	if cfgBase != "" {
		return cfgBase
	}
	return config.DefaultBaseURL
}

// lyricSig builds a compact signature for change detection across lyric pushes.
// Progress is deliberately not part of it: elapsed moves the overlay's word
// highlight without changing the line, so it is pushed on its own cadence.
func lyricSig(lines []ipc.LyricLineJSON, nextIdx int) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%d|", len(lines))
	for _, l := range lines {
		// Repeated choruses can have identical text but different cue windows.
		if l.Time != 0 || l.End != 0 {
			fmt.Fprintf(&sb, "%g/%g:", l.Time, l.End)
		}
		fmt.Fprintf(&sb, "%s|", l.Text)
	}
	fmt.Fprintf(&sb, "next=%d", nextIdx)
	return sb.String()
}

// Desktop lyrics always include every voice regardless of the TUI filter.
func lyricWindowJSON(data *lyrics.Data, timeline *lyrics.Timeline, elapsed time.Duration) []ipc.LyricLineJSON {
	indices := timeline.Context(elapsed, 2)
	if len(indices) == 0 {
		return nil
	}
	out := make([]ipc.LyricLineJSON, 0, len(indices))
	for _, i := range indices {
		line := data.Lines[i]
		// Sparse payloads can omit the next distinct start that implicitly
		// ends a voice. Supply that boundary from the full timeline.
		if line.End <= line.Time {
			line.End = timeline.ImplicitEnd(i)
		}
		prefix := ""
		if timeline.LabelDue(i) {
			prefix = agentPrefix(data, line)
		}
		agentName := ""
		if line.Agent != "" && data.Agents != nil {
			agentName = data.Agents[line.Agent]
		}
		out = append(out, ipc.LyricLineJSON{
			Time:      line.Time.Seconds(),
			End:       line.End.Seconds(),
			Text:      line.Text,
			Parts:     line.Parts,
			Words:     wordFragmentsJSON(line.Words),
			Prefix:    prefix,
			Agent:     line.Agent,
			AgentName: agentName,
		})
	}
	return out
}

// wordFragmentsJSON converts a line's word timings for IPC. A format without word
// timings yields nil, which omits the field entirely, and the fragments still
// concatenate back to the line's first display sub-line exactly.
func wordFragmentsJSON(words []lyrics.WordFragment) []ipc.WordJSON {
	if len(words) == 0 {
		return nil
	}
	out := make([]ipc.WordJSON, 0, len(words))
	for _, w := range words {
		out = append(out, ipc.WordJSON{Time: w.Time.Seconds(), End: w.End.Seconds(), Text: w.Text})
	}
	return out
}
