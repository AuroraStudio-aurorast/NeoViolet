package ui

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
)

type playbackSavedMsg struct {
	job *config.SaveJob
	err error
}

func (m *Model) startPlaybackSave(now time.Time) tea.Cmd {
	if m.exiting {
		return nil
	}
	job := m.preferences.StartPlayback(m.Config, now)
	if job == nil {
		return nil
	}
	return func() tea.Msg { return playbackSavedMsg{job: job, err: job.Run()} }
}

func (m *Model) finishPlaybackSave(msg playbackSavedMsg) {
	m.reportPlaybackSaveError(m.preferences.FinishPlayback(msg.job, msg.err))
}

func (m *Model) flushDeferredPlaybackPreferences() {
	m.reportPlaybackSaveError(m.preferences.FlushPlayback(m.Config, m.Audio.Volume))
}

func (m *Model) reportPlaybackSaveError(err error) {
	if err != nil {
		m.Error.Set(fmt.Sprintf("Playback preferences save failed: %v", err), 90)
	}
}
