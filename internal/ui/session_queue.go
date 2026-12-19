package ui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback/queue"
)

type queueEntry = queue.Entry

func (m *Model) appendQueue(t library.Track) {
	if m.send(playback.Command{Kind: playback.Append, Tracks: []library.Track{t}}).Err != nil {
		m.Info.Set("Wait for the new session queue to finish loading, then append", 120)
		return
	}
	m.Info.Set("Added to session queue", 90)
}
func (m *Model) playLibrarySelection() tea.Cmd {
	return m.selectTracks(m.pages.visible, m.pages.cursors[0])
}
func (m *Model) selectTracks(tracks []library.Track, index int) tea.Cmd {
	return m.navigate(playback.Command{Kind: playback.Select, Tracks: tracks, Index: index})
}
func (m *Model) stepQueue(delta int) tea.Cmd {
	kind := playback.Next
	if delta < 0 {
		kind = playback.Previous
	}
	return m.navigate(playback.Command{Kind: kind})
}
func (m *Model) editQueue(k playback.Kind, delta int) {
	if i := m.send(playback.Command{Kind: k, Index: m.pages.cursors[1], Delta: delta}).Cursor; i >= 0 {
		m.pages.cursors[1] = i
	}
}
func (m *Model) removeQueueEntry()      { m.editQueue(playback.Remove, 0) }
func (m *Model) undoQueueRemoval()      { m.editQueue(playback.Undo, 0) }
func (m *Model) reorderQueue(delta int) { m.editQueue(playback.Move, delta) }
func trackClock(track library.Track) string {
	if track.Duration <= 0 {
		return "--:--"
	}
	return formatDuration(track.Duration)
}
func queueClock(entries []queueEntry) string {
	var total time.Duration
	for _, entry := range entries {
		if entry.Track.Duration <= 0 {
			return "--:--"
		}
		total += entry.Track.Duration
	}
	return formatDuration(total)
}

func trackDescription(track library.Track) string {
	if track.Artist == "" && track.Album == "" {
		return "No artist or album tags"
	}
	if track.Artist == "" {
		return track.Album
	}
	if track.Album == "" {
		return track.Artist
	}
	return track.Artist + " / " + track.Album
}
