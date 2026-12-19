package ui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/app"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/logger"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

func handleMediaCtlReady(m *Model, msg MediaCtlReadyMsg) (tea.Model, tea.Cmd) {
	m.MediaCtl = msg.Controller
	logger.Debug("Media control layer initialized")
	return m, nil
}

func handleMediaCtlCmd(m *Model, msg MediaCtlMsg) (tea.Model, tea.Cmd) {
	cmd, ok := app.MediaCommand(msg.Command)
	if !ok {
		return m, nil
	}
	switch cmd.Kind {
	case playback.Next, playback.Previous:
		return m, m.navigate(cmd)
	case playback.SetVolume:
		if m.hasAudioTrack() {
			m.setVolume(cmd.Volume)
		}
	default:
		if m.hasAudioTrack() {
			m.control(cmd)
			if m.MediaCtl != nil && (cmd.Kind == playback.Seek || cmd.Kind == playback.SeekRelative) {
				m.MediaCtl.Update(m.buildPlayState())
			}
		}
	}
	return m, nil
}
