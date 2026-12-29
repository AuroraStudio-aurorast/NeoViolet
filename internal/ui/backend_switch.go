package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/catalog"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

var backendArgs = "[" + strings.Join(catalog.LiveIDs(), "|") + "]"

func backendStatus(s playback.Snapshot) string {
	if s.Backend == "" {
		return "Next load uses " + s.NextBackend
	}
	if s.Backend != s.NextBackend {
		return fmt.Sprintf("Playback backend: %s · Next load uses %s", s.Backend, s.NextBackend)
	}
	return "Playback backend: " + s.Backend
}

func runBackend(m *Model, inv invocation) (tea.Model, tea.Cmd) {
	if len(inv.Parts) == 1 {
		m.Info.Set(backendStatus(m.host.Driver().Snapshot()), 120)
		return m, nil
	}
	if len(inv.Parts) != 2 {
		m.Error.Set("Usage: backend "+backendArgs, 120)
		return m, nil
	}
	if m.Loading || m.exiting {
		m.Info.Set("Wait for playback to finish loading", 90)
		return m, nil
	}
	r := m.send(playback.Command{Kind: playback.SwitchBackend, Backend: inv.Parts[1], BackendPath: m.Config.MPVPath})
	if r.Err != nil {
		m.Error.Set(r.Err.Error(), 150)
		return m, nil
	}
	if r.Event == playback.BackendSwitched {
		m.Info.SetSuccess(backendStatus(r.Snapshot), 120)
		return m, nil
	}
	return m, m.submission(r, false)
}
