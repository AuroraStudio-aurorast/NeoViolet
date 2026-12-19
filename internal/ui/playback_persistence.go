package ui

import (
	"fmt"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
)

const playbackSaveDelay = 250 * time.Millisecond

type playbackSaveJob struct {
	volumeRevision uint64
	modeRevision   uint64
	run            func() playbackSavedMsg
}
type playbackSavedMsg struct {
	job *playbackSaveJob
	err error
}

// Volume and mode changes share this coalesced writer. Input updates memory
// immediately; the existing tick saves a snapshot after a quiet period.
func (m *Model) saveVolumeConfig() {
	if m.Config.DefaultVolume == m.Audio.Volume {
		return
	}
	m.Config.DefaultVolume = m.Audio.Volume
	m.schedulePlaybackSave()
}

func (m *Model) schedulePlaybackSave() {
	m.playbackSavePending = true
	m.playbackSaveDue = time.Now().Add(playbackSaveDelay)
}

func (m *Model) startPlaybackSave(now time.Time) tea.Cmd {
	if m.exiting || !m.playbackSavePending || m.playbackSave != nil || m.configSave != nil || m.playbackSaveDue.IsZero() || now.Before(m.playbackSaveDue) {
		return nil
	}
	snapshot := m.Config.Clone()
	job := &playbackSaveJob{volumeRevision: m.volumeRevision, modeRevision: m.modeRevision}
	job.run = sync.OnceValue(func() playbackSavedMsg {
		return playbackSavedMsg{job: job, err: snapshot.Save()}
	})
	m.playbackSave = job
	m.playbackSavePending = false
	return func() tea.Msg { return job.run() }
}

func (m *Model) finishPlaybackSave(msg playbackSavedMsg) {
	if m.playbackSave != msg.job {
		return
	}
	m.playbackSave = nil
	if msg.err != nil {
		m.playbackSavePending = true
		// Keep the value for the next change, explicit save or shutdown retry.
		// Do not hammer an unavailable disk on every UI tick.
		if m.volumeRevision == msg.job.volumeRevision && m.modeRevision == msg.job.modeRevision {
			m.playbackSaveDue = time.Time{}
		}
		m.Error.Set(fmt.Sprintf("Playback preferences save failed: %v", msg.err), 90)
	}
}

// Shutdown joins the same immutable writer the command runs. Explicit settings
// saves join it inside their worker; neither path depends on host scheduling.
func (m *Model) flushPlaybackSave() {
	if job := m.playbackSave; job != nil {
		m.finishPlaybackSave(job.run())
	}
}

func (m *Model) flushDeferredPlaybackPreferences() {
	if !m.playbackSavePending {
		return
	}
	m.Config.DefaultVolume = m.Audio.Volume
	if err := m.Config.Save(); err != nil {
		m.playbackSaveDue = time.Time{}
		m.Error.Set(fmt.Sprintf("Playback preferences save failed: %v", err), 90)
		return
	}
	m.playbackSavePending = false
}
