package ui

import tea "charm.land/bubbletea/v2"

func (m *Model) loadSettingsLyrics() tea.Cmd {
	m.invalidateLyricRequests()
	return m.loadTrackLyrics(m.Audio.CurrentPath(), "")
}

func (m *Model) invalidateLyricRequests() {
	m.lyricSession.Invalidate()
	m.LyricsFetching = false
}

func (m *Model) cancelLyricRequest() {
	m.lyricSession.Cancel()
	m.LyricsFetching = false
}
