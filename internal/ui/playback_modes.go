package ui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
)

var playbackModeArgs = "[" + strings.Join(config.PlaybackModes(), "|") + "]"

func playbackModeLabel(mode string) string {
	switch mode {
	case config.PlaybackRepeatOne:
		return "Repeat one"
	case config.PlaybackShuffle:
		return "Shuffle"
	default:
		return "Order"
	}
}

func (m *Model) playbackMode() string {
	if config.ValidPlaybackMode(m.Config.PlaybackMode) {
		return m.Config.PlaybackMode
	}
	return config.PlaybackOrder
}

func (m *Model) setPlaybackMode(mode string) {
	changed := m.playbackMode() != mode
	pendingConflict := m.configSave != nil && m.configSave.snapshot.PlaybackMode != mode
	if changed || pendingConflict {
		m.Config.PlaybackMode = mode
		m.modeRevision++
		if changed {
			m.configurePlayback()
		}
		m.schedulePlaybackSave()
	}
	if p := m.pages; p != nil {
		p.baseline.PlaybackMode = mode
		if !p.changed["playback_mode"] {
			p.draft.PlaybackMode = mode
		}
		if p.draft.PlaybackMode == mode {
			delete(p.changed, "playback_mode")
		}
		p.dirty = len(p.changed) > 0
		for i := range p.settings {
			if p.settings[i].key == "playback_mode" {
				p.settings[i].value = p.draft.PlaybackMode
				p.settings[i].savedValue = mode
			}
		}
	}
	m.Info.Set("Playback mode: "+playbackModeLabel(mode), 90)
}

func (m *Model) cyclePlaybackMode() {
	modes := config.PlaybackModes()
	current := slices.Index(modes, m.playbackMode())
	m.setPlaybackMode(modes[(current+1)%len(modes)])
}

func runMode(m *Model, inv invocation) (tea.Model, tea.Cmd) {
	if len(inv.Parts) == 1 {
		m.Info.Set("Playback mode: "+playbackModeLabel(m.playbackMode()), 90)
		return m, nil
	}
	if len(inv.Parts) == 2 && config.ValidPlaybackMode(inv.Parts[1]) {
		m.setPlaybackMode(inv.Parts[1])
		return m, nil
	}
	m.Error.Set("Usage: mode "+playbackModeArgs, m.Config.Error.Duration)
	return m, nil
}
