package ui

import (
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/app"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/ipc"
)

func (m *Model) pushIPCState(force bool) {
	if m.ipcServer == nil || m.ipcSession == 0 || m.exiting {
		return
	}
	dir, _ := config.Dir()
	state := app.GUIState(m.presentation(), m.DesktopLyricsEnabled, dir)
	last, discrete := m.ipcLastState, state
	last.Position, discrete.Position = 0, 0
	now := time.Now()
	if !force && m.Audio.SeekRevision == m.ipcLastSeekRevision && (state == m.ipcLastState || (last == discrete && now.Sub(m.ipcLastPush) < 250*time.Millisecond)) {
		return
	}
	m.ipcRevision++
	frame := state
	frame.Revision = m.ipcRevision
	if err := m.ipcServer.SendTo(m.ipcSession, ipc.Message{Type: "state", State: &frame}); err == nil {
		m.ipcLastState = state
		m.ipcLastSeekRevision = m.Audio.SeekRevision
		m.ipcLastPush = now
	}
}
