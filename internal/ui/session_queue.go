package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback/queue"
)

type queueEntry = queue.Entry
type shuffleState = queue.ShuffleState

const shuffleHistoryLimit = queue.ShuffleHistoryLimit

func queueIndex(entries []queueEntry, id uint64) int { return queue.Index(entries, id) }

func (m *Model) newQueueEntry(t library.Track) queue.Entry { return m.session.NewEntry(t) }
func (m *Model) appendQueue(t library.Track) {
	if !m.session.Append(t, m.queueIntent) {
		m.Info.Set("Wait for the new session queue to finish loading, then append", 120)
		return
	}
	m.Info.Set("Added to session queue", 90)
}
func (m *Model) playLibrarySelection() tea.Cmd {
	return m.requestIntent(m.session.Select(m.pages.visible, m.pages.cursors[0]))
}
func (m *Model) requestQueueLoad(entry queue.Entry, entries []queue.Entry, replace bool) tea.Cmd {
	return m.requestIntent(queue.Load(entry, entries, replace))
}
func (m *Model) requestIntent(intent *queue.Intent) tea.Cmd {
	if intent == nil {
		return nil
	}
	_, cmd := handleLoadTrack(m, LoadTrackMsg{Path: intent.Track.Path})
	intent.Generation = m.loadGeneration
	m.queueIntent = intent
	return cmd
}
func (m *Model) stepQueue(delta int) tea.Cmd {
	intent, exhausted := m.session.Step(delta, m.playbackMode(), m.queueIntent)
	if exhausted {
		m.Info.Set("No other shuffle tracks could be loaded. Press Next to retry.", 120)
	}
	return m.requestIntent(intent)
}
func (m *Model) acceptQueueTrack(path string) {
	sourcePath := path
	if parsed, ok := audiourl.Parse(path); ok {
		sourcePath = parsed.Path
	}
	track := library.Track{Path: path, Title: m.Audio.CurrentSong, Artist: m.Audio.Artist, Album: m.Audio.Album, Duration: m.Audio.Duration, Format: strings.ToUpper(strings.TrimPrefix(filepath.Ext(sourcePath), "."))}
	m.session.Accept(m.queueIntent, track, m.playbackMode())
	m.queueIntent = nil
	m.pages.cursors[1] = max(0, m.session.CurrentIndex())
}
func (m *Model) failQueueLoad() {
	m.session.Fail(m.queueIntent, m.Config.TrackSwitchMode == config.TrackSwitchImmediate)
	m.queueIntent = nil
}
func (m *Model) removeQueueEntry() {
	if i := m.session.Remove(m.pages.cursors[1], m.queueIntent); i >= 0 {
		m.pages.cursors[1] = i
	}
}
func (m *Model) undoQueueRemoval() {
	if i := m.session.Undo(m.queueIntent); i >= 0 {
		m.pages.cursors[1] = i
	}
}
func (m *Model) reorderQueue(delta int) {
	if i := m.session.Move(m.pages.cursors[1], delta); i >= 0 {
		m.pages.cursors[1] = i
	}
}
func (m *Model) advanceQueueAtEnd() tea.Cmd {
	if m.Loading || m.Audio.Player == nil {
		return nil
	}
	ended, err := m.Audio.PollEnd()
	if !ended {
		return nil
	}
	if err != nil {
		m.Error.Set(fmt.Sprintf("Playback failed: %v", err), 120)
		return nil
	}
	if m.playbackMode() == config.PlaybackRepeatOne && m.session.CurrentIndex() >= 0 {
		return m.repeatQueueEntry()
	}
	cmd := m.stepQueue(1)
	if cmd == nil {
		m.Info.Set("End of session queue", 90)
	}
	return cmd
}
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
