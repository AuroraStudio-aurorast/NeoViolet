package ui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/catalog"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
)

func TestRendererPicker(t *testing.T) {
	m := wiredSettingsModel(t)
	defer m.Close()
	devices := []catalog.Device{
		{Name: "First", Location: "http://192.168.1.3/desc.xml"},
		{Name: "Second", Location: "http://192.168.1.4/desc.xml"},
	}
	m.BindRendererDiscovery(func(ctx context.Context) ([]catalog.Device, error) {
		return devices, ctx.Err()
	})
	p := m.pages
	p.cursors[3] = settingIndex(m, "UPnP device URL (restart)")
	initial := pageKey(m, 'd', "d")
	if initial == nil || p.picker != "renderers" {
		t.Fatal("discovery not started")
	}
	pageKey(m, tea.KeyDown, "")
	pageKey(m, tea.KeyEsc, "")
	next := pageKey(m, 'd', "d")
	if next == nil {
		t.Fatal("could not restart discovery")
	}
	stale := initial().(rendererResult)
	if stale.err == nil {
		t.Fatal("cancel did not reach discovery")
	}
	m.Update(stale)
	if p.renderers.pending == nil || len(p.pickerItems()) != 0 {
		t.Fatal("obsolete discovery replaced pending request")
	}
	m.Update(next())
	if len(p.pickerItems()) != 2 {
		t.Fatal(p.pickerItems())
	}
	pageKey(m, tea.KeyDown, "")
	pageKey(m, tea.KeyEnter, "")
	if p.picker != "" || p.draft.UPnPDevice != devices[1].Location || m.Config.UPnPDevice != "" {
		t.Fatal("wrong device or preference changed early")
	}
	if err := p.setDraftField(settingIndex(m, "Playback backend"), "upnp"); err != nil {
		t.Fatal(err)
	}
	completeSettingsCmd(t, m, pageKey(m, 's', "s"))
	if !strings.Contains(m.Info.Message, "Restart NeoViolet") {
		t.Fatal(m.Info.Message)
	}
	cfg, err := config.Load()
	if err != nil || cfg.PlaybackBackend != "upnp" || cfg.UPnPDevice != devices[1].Location {
		t.Fatal("invalid persisted selection", err)
	}
}
