package ui

import (
	"errors"
	"fmt"
	"path/filepath"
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

func (m *Model) lyricTrack() fetch.TrackMeta {
	return fetch.TrackMeta{Title: m.Audio.CurrentSong, Artist: m.Audio.Artist, Album: m.Audio.Album, Duration: m.Audio.Duration.Seconds()}
}

func (m *Model) startLyrics(path string, mode engine.Mode, preferred string) tea.Cmd {
	cfg := m.Config.Lyrics.Fetch
	request := engine.Request{Path: path, Mode: mode, Preferred: preferred, Priority: m.Config.Lyrics.FormatPriority,
		Generation: m.activeGeneration, OnlineEnabled: cfg.Enabled, Synthetic: format.IsSyntheticFormat(filepath.Ext(path)), Track: m.lyricTrack()}
	opts := fetch.Opts{BaseURL: effectiveBaseURL(cfg.BaseURL), Timeout: time.Duration(cfg.Timeout) * time.Second, InsecureTLS: cfg.InsecureTLS, Basic: cfg.Security == "basic"}
	return m.applyLyricStep(m.lyricSession.Start(request, opts))
}

func (m *Model) completeLyrics(result engine.Result) tea.Cmd {
	if m.exiting {
		return nil
	}
	step, ok := m.lyricSession.Complete(result, m.activeGeneration, m.lyricTrack(), m.Audio.HasPlayer() && m.Config.Lyrics.Enabled)
	if !ok || (step.Request.Mode == engine.Automatic && !m.Config.Lyrics.Enabled) {
		return nil
	}
	return m.applyLyricStep(step)
}

func (m *Model) applyLyricStep(step engine.Step) tea.Cmd {
	m.LyricsFetching = step.Online && step.Run != nil
	switch {
	case step.Run != nil:
		if step.Request.Mode == engine.Refresh {
			m.Info.Set("Refreshing lyrics", m.Config.Error.Duration)
		}
		return func() tea.Msg { return step.Run() }
	case step.Err != nil:
		m.showLyricError(step)
	case step.Data != nil:
		m.mountLyrics(step.Data)
	case step.Request.Mode == engine.LocalOnly:
		message := "No lyrics found for current track"
		if name := step.Request.Preferred; name != "" {
			message = fmt.Sprintf("No lyrics found for format: %s (available: %s)", name, strings.Join(lyrics.AvailableParsers(), ", "))
		}
		m.Error.Set(message, m.Config.Error.Duration)
	}
	return nil
}

func (m *Model) showLyricError(step engine.Step) {
	err := step.Err
	switch {
	case !step.Online:
		m.Info.Visible = false
		m.Error.Set(fmt.Sprintf("Lyrics: %v", err), m.Config.Error.Duration)
	case step.Rejected:
		if step.Request.Mode == engine.Automatic {
			return
		}
		if errors.Is(err, fetch.ErrRateLimited) {
			m.Error.Set(fmt.Sprintf("Rate limited, retry in %s", shortDur(step.RetryAfter)), m.Config.Error.Duration)
		} else {
			m.Error.Set(fmt.Sprintf("Cannot fetch online lyrics: %v", err), m.Config.Error.Duration)
		}
	case errors.Is(err, engine.ErrClearCache):
		m.Info.Visible = false
		m.Error.Set(err.Error(), m.Config.Error.Duration)
	case errors.Is(err, fetch.ErrOffline):
		logger.Debug("lyrics fetch offline, skipped")
	case errors.Is(err, fetch.ErrRateLimited):
		logger.Warn("lyrics fetch rate limited")
	default:
		logger.Debug("lyrics fetch failed", "err", err)
	}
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
	return m.startLyrics(path, engine.Automatic, preferred)
}

func (m *Model) fetchLyricsManual() tea.Cmd {
	m.invalidateLyricRequests()
	return m.startLyrics("", engine.OnlineOnly, "")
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
