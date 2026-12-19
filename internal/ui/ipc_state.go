package ui

func (m *Model) pushIPCState(force bool) {
	if m.ipcServer != nil && m.ipcSession != 0 && !m.exiting {
		m.host.Publish(m.DesktopLyricsEnabled, force)
	}
}
