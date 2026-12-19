package ui

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/anim"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

func (m *Model) finishAudioLoad() {
	if m.Audio.Loading {
		return
	}
	if m.Loading && !m.switchingTrack {
		fmt.Fprint(os.Stdout, "\033[2K\r")
	}
	m.Loading, m.switchingTrack = false, false
	fmt.Fprint(os.Stdout, "\033]9;4;0;0\a")
}

func (m *Model) beginDisplay(s playback.Snapshot, startup bool) {
	m.finishIPCOpen("cancelled", "Superseded by another file")
	m.loadGeneration = s.LoadID
	m.preferredLyricFormat = ""
	if m.Audio.Lyrics != nil {
		m.preferredLyricFormat = m.Audio.Lyrics.Format
	}
	if !s.HasTrack && s.TrackID != m.activeGeneration {
		m.followTrackAnimation = m.followTrackAnimation || m.animVisible() || m.animAuto() || m.Anim.Loading
		m.heldTrackAnimation = m.heldTrackAnimation || m.Anim.Held()
		m.cancelLyricRequest()
		m.Audio.resetTrackDisplay()
		m.Accent = nil
		m.LyricsFetching = false
		m.Anim.Close()
		m.activeGeneration = s.TrackID
		m.rebuildProgressBar()
		if m.MediaCtl != nil {
			m.MediaCtl.Update(m.buildPlayState())
		}
	}
	m.Loading, m.switchingTrack, m.loadingTick = true, !startup, 0
	fmt.Fprint(os.Stdout, "\033]9;4;3;0\a")
}

func (m *Model) playbackEvent(r playback.Result) tea.Cmd {
	if m.exiting {
		return nil
	}
	if r.Resync {
		return m.restorePlayback(r)
	}
	if r.Event == playback.Canceled || r.Event == playback.Unchanged {
		return nil
	}
	s := r.Snapshot
	if s.LoadID < m.loadGeneration && (r.Event != playback.Accepted || m.driver.Snapshot().TrackID != s.TrackID) {
		return nil
	}
	if r.Event == playback.Loading && s.LoadID == m.loadGeneration {
		return nil
	}
	m.project(s)
	switch r.Event {
	case playback.Loading:
		m.beginDisplay(s, false)
	case playback.Rewinding:
		m.loadGeneration = s.LoadID
		m.Loading, m.switchingTrack, m.loadingTick = true, true, 0
	case playback.Rewound:
		m.finishAudioLoad()
		if r.Err != nil {
			m.Error.Set(fmt.Sprintf("Repeat failed: %v", r.Err), 120)
		}
	case playback.Accepted:
		if s.LoadID == m.loadGeneration {
			m.finishAudioLoad()
			m.finishIPCOpen("succeeded", "")
		}
		return m.presentTrack(s)
	case playback.Failed:
		m.finishAudioLoad()
		message := fmt.Sprintf("Failed to load audio: %v", r.Err)
		m.Error.Set(message, 180)
		m.finishIPCOpen("failed", message)
	case playback.PlaybackFailed:
		m.Error.Set(fmt.Sprintf("Playback failed: %v", r.Err), 120)
	case playback.Exhausted:
		m.Info.Set("No other shuffle tracks could be loaded. Press Next to retry.", 120)
	case playback.Ended:
		m.Info.Set("End of session queue", 90)
	}
	return nil
}

// A stalled renderer may outlive many complete songs. Rebuild the active
// presentation once, leaving newer requests and their receipts untouched.
func (m *Model) restorePlayback(r playback.Result) tea.Cmd {
	s := r.Snapshot
	if s.LoadID < m.loadGeneration {
		return nil
	}
	m.project(s)
	if s.LoadID > m.loadGeneration {
		m.beginDisplay(s, false)
	}
	if !s.Loading {
		m.finishAudioLoad()
	}
	if r.Event == playback.Failed {
		m.finishIPCOpen("failed", fmt.Sprint(r.Err))
		m.Error.Set(fmt.Sprintf("Failed to load audio: %v", r.Err), 180)
	} else if s.HasTrack && !s.Loading {
		m.finishIPCOpen("succeeded", "")
	}
	if s.HasTrack && s.TrackID != m.activeGeneration {
		return m.presentTrack(s)
	}
	return nil
}

func (m *Model) presentTrack(s playback.Snapshot) tea.Cmd {
	m.cancelLyricRequest()
	m.Audio.resetTrackDisplay()
	m.Audio.LastSentLyricSig = ""
	m.Accent = nil
	m.activeGeneration = s.TrackID
	m.Audio.CurrentSong, m.Audio.Artist, m.Audio.Album = s.Title, s.Artist, s.Album
	if m.Audio.Artist == "" {
		m.Audio.Artist = "Unknown Artist"
	}
	m.pages.cursors[1] = max(0, m.session.CurrentIndex())
	m.rebuildProgressBar()
	m.LyricsFetching = false
	cmds := []tea.Cmd{m.loadTrackAnimation(s.Path)}
	if m.Config.Lyrics.Enabled {
		cmds = append(cmds, m.loadTrackLyrics(s.Path, m.preferredLyricFormat))
		m.preferredLyricFormat = ""
	}
	if m.Config.Accent.IsEnabled() {
		cmds = append(cmds, loadAccentCmd(s.Cover, s.TrackID))
	}
	if m.MediaCtl != nil {
		m.MediaCtl.Update(m.buildPlayState())
	}
	return tea.Batch(cmds...)
}

func handleLoadTrack(m *Model, msg LoadTrackMsg) (tea.Model, tea.Cmd) {
	if m.exiting {
		return m, nil
	}
	return m, m.navigate(playback.Command{Kind: playback.Open, Path: msg.Path})
}

// Sidecars follow accepted audio only: a failed replacement leaves the current
// animation (and its warnings) untouched.
func (m *Model) loadTrackAnimation(path string) tea.Cmd {
	follow := m.followTrackAnimation || m.animVisible() || m.animAuto() || (m.Anim != nil && m.Anim.Loading)
	m.followTrackAnimation = false
	held := m.heldTrackAnimation || (m.Anim != nil && m.Anim.Held())
	m.heldTrackAnimation = false
	m.Anim.Close()
	m.animRequested = false
	if !follow || audiourl.IsHTTP(path) {
		return nil
	}
	plan := m.layoutPlan()
	load := anim.Load{Path: path, Columns: plan.ContentInnerW, Lines: plan.ContentInnerH, GateMode: m.gateMode()}
	if reading, low := m.Anim.LowBattery(m.warnBelow()); low {
		if held {
			m.Anim.Hold(reading, load)
		} else {
			m.Info.Set(animSkippedMessage(reading.Percent), m.Config.Error.Duration)
		}
		return nil
	}
	return m.Anim.LoadFor(load)
}
