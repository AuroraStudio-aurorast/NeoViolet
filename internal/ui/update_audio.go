package ui

import (
	"fmt"
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/anim"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/logger"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics"
)

func (m *Model) finishAudioLoad() {
	m.pendingLoad.cancel()
	m.pendingLoad = nil
	if m.rewindLoad != nil {
		return
	}
	// Only startup draws on the normal screen. Runtime loads leave cleanup
	// to the renderer so its cached helpbar still matches the terminal.
	if m.Loading && !m.switchingTrack {
		fmt.Fprint(os.Stdout, "\033[2K\r")
	}
	m.Loading = false
	m.switchingTrack = false
	fmt.Fprint(os.Stdout, "\033]9;4;0;0\a")
}

func handleAudioLoadFailed(m *Model, msg AudioLoadFailedMsg) (tea.Model, tea.Cmd) {
	if m.exiting || msg.Generation != m.loadGeneration {
		return m, nil
	}
	m.finishAudioLoad()
	m.failQueueLoad()
	m.Error.Set(msg.Message, msg.Timer)
	m.finishIPCOpen("failed", msg.Message)
	return m, nil
}

func handleAudioLoaded(m *Model, msg AudioLoadedMsg) (tea.Model, tea.Cmd) {
	if m.exiting || msg.Generation != m.loadGeneration {
		discardAudioLoaded(msg)
		return m, nil
	}
	if msg.load != nil && !msg.load.take() {
		return m, nil
	}

	if err := m.applyEffectsTo(msg.Player); err != nil {
		_ = msg.Player.Close()
		m.finishAudioLoad()
		m.failQueueLoad()
		message := fmt.Sprintf("Failed to apply effects: %v", err)
		m.Error.Set(message, 180)
		m.finishIPCOpen("failed", message)
		return m, nil
	}
	current := m.Audio.Player
	wasPlaying := current != nil && current.IsPlaying()
	if wasPlaying {
		current.Pause()
	}
	msg.Player.SetVolume(m.Audio.Volume)
	if err := msg.Player.Play(); err != nil {
		_ = msg.Player.Close()
		message := fmt.Sprintf("Failed to start playback: %v", err)
		if wasPlaying {
			if resumeErr := current.Play(); resumeErr != nil {
				message += fmt.Sprintf("; failed to resume current track: %v", resumeErr)
			}
			m.Audio.IsPlaying = current.IsPlaying()
		}
		m.finishAudioLoad()
		m.failQueueLoad()
		m.Error.Set(message, 180)
		m.finishIPCOpen("failed", message)
		return m, nil
	}

	m.cancelRewind()
	m.finishAudioLoad()
	m.Audio.Close()
	m.Audio.Reset()
	m.Audio.LastSentLyricSig = ""
	m.Accent = nil
	m.activeGeneration = msg.Generation
	m.rebuildProgressBar()
	m.LyricsFetching = false
	m.fetchCmd = nil
	m.Audio.Player = msg.Player
	m.Audio.Duration = msg.Player.Duration()

	if msg.Player.Title() != "" {
		m.Audio.CurrentSong = msg.Player.Title()
		logger.Info("Audio loaded", "title", msg.Player.Title(), "artist", msg.Player.Artist())
	} else {
		m.Audio.CurrentSong = filepath.Base(audio.RedactSource(msg.Path))
		logger.Info("Audio loaded (no tags)", "file", filepath.Base(audio.RedactSource(msg.Path)))
	}
	if msg.Player.Artist() != "" {
		m.Audio.Artist = msg.Player.Artist()
	} else {
		m.Audio.Artist = "Unknown Artist"
	}
	if msg.Player.Album() != "" {
		m.Audio.Album = msg.Player.Album()
	}

	m.acceptQueueTrack(msg.Path)
	m.Audio.IsPlaying = true

	// Apply --seek flag: seek to initial position after playing starts
	if m.pendingSeek > 0 {
		seekPos := m.pendingSeek
		if seekPos > m.Audio.Duration {
			seekPos = m.Audio.Duration
		}
		logger.Info("Initial seek", "to", seekPos)
		_ = m.Audio.SeekPlayer(seekPos)
		m.pendingSeek = 0
	}

	if m.Config.Lyrics.Enabled {
		preferred := m.preferredLyricFormat
		m.preferredLyricFormat = ""
		var data *lyrics.Data
		var err error
		if !remoteAudioLocation(msg.Path) {
			data, err = lyrics.FindAndParsePreferred(msg.Path, m.Config.Lyrics.FormatPriority, preferred)
		}
		if err != nil {
			m.Error.Set(fmt.Sprintf("Failed to parse lyrics: %v", err), 180)
		} else if data != nil {
			m.Audio.Lyrics = data
			m.Audio.LyricIndex = -1
			m.Audio.ShowLyrics = true
		} else if cmd := m.maybeFetchLyrics(msg.Path); cmd != nil {
			m.fetchCmd = cmd
		}
	}

	m.finishIPCOpen("succeeded", "")
	cmds := []tea.Cmd{m.loadTrackAnimation(msg.Path)}
	if m.fetchCmd != nil {
		cmds = append(cmds, m.fetchCmd)
		m.fetchCmd = nil
	}
	if m.Config.Accent.IsEnabled() {
		cmds = append(cmds, loadAccentCmd(msg.Player, m.activeGeneration))
	}
	if m.MediaCtl != nil {
		m.MediaCtl.Update(m.buildPlayState())
	}
	return m, tea.Batch(cmds...)
}

// handleLoadTrack prepares a replacement while the current track stays active.
func handleLoadTrack(m *Model, msg LoadTrackMsg) (tea.Model, tea.Cmd) {
	if m.exiting {
		return m, nil
	}
	m.finishIPCOpen("cancelled", "Superseded by another file")
	logger.Info("Loading new track", "path", audio.RedactSource(msg.Path))
	m.loadGeneration++
	m.queueIntent = nil
	m.pendingSeek = 0
	if m.Audio.Lyrics != nil {
		m.preferredLyricFormat = m.Audio.Lyrics.Format
	} else {
		m.preferredLyricFormat = ""
	}
	if m.Config.TrackSwitchMode == config.TrackSwitchImmediate {
		m.cancelRewind()
		m.followTrackAnimation = m.followTrackAnimation || m.animVisible() || m.animAuto() || m.Anim.Loading
		m.heldTrackAnimation = m.heldTrackAnimation || m.Anim.Held()
		m.Audio.Close()
		m.Audio.Reset()
		m.Accent = nil
		m.LyricsFetching = false
		m.Anim.Close()
		m.activeGeneration = m.loadGeneration
		m.rebuildProgressBar()
		if m.MediaCtl != nil {
			m.MediaCtl.Update(m.buildPlayState())
		}
	}
	m.Loading = true
	m.loadingTick = 0
	m.switchingTrack = true
	return m, m.startAudioLoad(msg.Path)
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
	if !follow || remoteAudioLocation(path) {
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
