package ui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

func (m *Model) waitPlayback() tea.Cmd {
	sub := m.events
	if sub == nil {
		return nil
	}
	return func() tea.Msg {
		r, ok := sub.Next(context.Background())
		if !ok {
			return nil
		}
		return r
	}
}

func (m *Model) configurePlayback() {
	m.send(playback.Command{Kind: playback.Configure, Mode: m.playbackMode(), Immediate: m.Config.TrackSwitchMode == config.TrackSwitchImmediate, Options: playback.Options{SoundfontPath: m.Config.SoundfontPath, TrackerBackend: m.Config.TrackerBackend}})
}

func (m *Model) presentation() playback.Snapshot {
	s := m.Audio.Snapshot
	s.Title, s.Mode, s.TrackID, s.Loading = m.Audio.CurrentSong, m.playbackMode(), m.activeGeneration, m.Loading
	return s
}

// Clock samples cannot commit a new track ahead of its ordered event.
func (m *Model) sampleClock() {
	s := m.driver.Snapshot()
	if s.TrackID == m.activeGeneration && s.LoadID == m.loadGeneration {
		m.project(s)
	}
}

func (m *Model) project(s playback.Snapshot) {
	if s.Revision < m.Audio.Revision {
		return
	}
	if s.QueueRevision != m.Audio.QueueRevision {
		m.session, m.queueIntent = m.driver.Queue()
	}
	s.Artist, s.Album = m.Audio.Artist, m.Audio.Album
	m.Audio.Snapshot = s
}

func (m *Model) send(cmd playback.Command) playback.Result {
	r := m.driver.Submit(cmd)
	m.project(r.Snapshot)
	return r
}

func (m *Model) control(cmd playback.Command) {
	if err := m.send(cmd).Err; err != nil {
		m.Error.Set(err.Error(), m.Config.Error.Duration)
	}
}

func (m *Model) seek(pos time.Duration, relative bool) {
	kind := playback.Seek
	if relative {
		kind = playback.SeekRelative
	}
	m.control(playback.Command{Kind: kind, Position: pos})
}

func (m *Model) startAudioLoad(path string) tea.Cmd {
	pos := m.pendingSeek
	m.pendingSeek = 0
	return m.request(playback.Command{Kind: playback.Open, Path: path, Position: pos}, true)
}

func (m *Model) navigate(cmd playback.Command) tea.Cmd { return m.request(cmd, false) }

func (m *Model) request(cmd playback.Command, startup bool) tea.Cmd {
	m.configurePlayback()
	r := m.send(cmd)
	if r.Event == playback.Loading {
		m.beginDisplay(r.Snapshot, startup)
	} else if r.Event != playback.Unchanged {
		m.playbackEvent(r)
	}
	if r.Work != nil {
		return func() tea.Msg {
			if result := r.Work(); result != nil {
				return result
			}
			return nil
		}
	}
	return nil
}
