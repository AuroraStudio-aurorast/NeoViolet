package ui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics/engine"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics/fetch"
)

type settingsLyricsMsg struct {
	request    engine.Request
	generation int
	revision   uint64
	data       *lyrics.Data
	err        error
}

func (m *Model) loadSettingsLyrics() tea.Cmd {
	m.invalidateLyricRequests()
	return m.loadTrackLyrics(m.Audio.CurrentPath(), "")
}

// Local reads and parsing run on a worker. Only a current result may start
// the provider fallback, and explicit format selections never fall back.
func (m *Model) localLyrics(request engine.Request) tea.Cmd {
	revision := m.settingsLyricsRevision
	ctx, cancel := context.WithCancel(context.Background())
	m.cancelLyrics = cancel
	return func() tea.Msg {
		defer cancel()
		data, err := request.Local(ctx)
		return settingsLyricsMsg{request: request, generation: request.Generation, revision: revision, data: data, err: err}
	}
}

func (m *Model) applySettingsLyrics(msg settingsLyricsMsg) tea.Cmd {
	if m.exiting || msg.generation != m.activeGeneration || msg.revision != m.settingsLyricsRevision || (msg.request.Mode == engine.Automatic && !m.Config.Lyrics.Enabled) {
		return nil
	}
	m.cancelLyrics = nil
	if msg.err != nil {
		m.Info.Visible = false
		m.Error.Set(fmt.Sprintf("Lyrics: %v", msg.err), m.Config.Error.Duration)
		return nil
	}
	if msg.data != nil {
		m.mountLyrics(msg.data)
		return nil
	}
	if msg.request.Mode == engine.LocalOnly {
		message := "No lyrics found for current track"
		if name := msg.request.Preferred; name != "" {
			message = fmt.Sprintf("No lyrics found for format: %s (available: %s)", name, strings.Join(lyrics.AvailableParsers(), ", "))
		}
		m.Error.Set(message, m.Config.Error.Duration)
		return nil
	}
	if m.Audio.HasPlayer() {
		return m.maybeFetchLyrics(m.Audio.CurrentPath())
	}
	return nil
}

// Old requests keep their own session cache. They can still populate the disk
// cache, but cannot leave pending markers or results in the new request epoch.
// Provider cooldown is separate and deliberately survives this invalidation.
func (m *Model) invalidateLyricRequests() {
	m.cancelLyricRequest()
	m.fetchCache = fetch.NewCache()
}

// Preserve completed session hits when changing tracks. Settings changes
// also discard the cache because the provider or validation policy may differ.
func (m *Model) cancelLyricRequest() {
	m.settingsLyricsRevision++
	if m.cancelLyrics != nil {
		m.cancelLyrics()
		m.cancelLyrics = nil
	}
	m.LyricsFetching = false
}
