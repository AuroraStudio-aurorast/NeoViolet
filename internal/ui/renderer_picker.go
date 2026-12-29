package ui

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/catalog"
)

type rendererPicker struct {
	discover func(context.Context) ([]catalog.Device, error)
	pending  *rendererSearch
	devices  []catalog.Device
	labels   []string
}
type rendererSearch struct{ stop context.CancelFunc }
type rendererResult struct {
	request *rendererSearch
	devices []catalog.Device
	err     error
}

// BindRendererDiscovery supplies the optional device chooser at startup.
func (m *Model) BindRendererDiscovery(discover func(context.Context) ([]catalog.Device, error)) {
	m.pages.renderers.discover = discover
}

func (r *rendererPicker) cancel() {
	if r.pending != nil {
		r.pending.stop()
		r.pending = nil
	}
	r.devices = nil
	r.labels = nil
}

func (p *pageState) discoverRenderers() tea.Cmd {
	discover := p.renderers.discover
	if discover == nil {
		return nil
	}
	p.renderers.cancel()
	p.picker, p.pickerField, p.pickerIndex = "renderers", p.cursors[3], 0
	p.pickerError = "Searching for UPnP devices… · Esc Cancel"
	ctx, cancel := context.WithCancel(context.Background())
	req := &rendererSearch{stop: cancel}
	p.renderers.pending = req
	return func() tea.Msg {
		defer cancel()
		devices, err := discover(ctx)
		return rendererResult{req, devices, err}
	}
}

func (p *pageState) applyRenderers(msg rendererResult) {
	if p.picker != "renderers" || p.renderers.pending != msg.request {
		return
	}
	p.renderers.pending = nil
	switch {
	case msg.err != nil:
		p.pickerError = "Discovery failed. Enter a device URL manually · Esc Back"
	case len(msg.devices) == 0:
		p.pickerError = "No renderers found · Esc Back"
	default:
		p.pickerError = ""
		p.renderers.devices = msg.devices
		for _, d := range msg.devices {
			p.renderers.labels = append(p.renderers.labels, d.Name+" · "+d.Location)
		}
	}
}

func (p *pageState) updateRendererPicker(k string) {
	switch k {
	case "esc", "ctrl+g":
	case "up", "k":
		p.pickerIndex = max(0, p.pickerIndex-1)
		return
	case "down", "j":
		p.pickerIndex = max(0, min(len(p.renderers.devices)-1, p.pickerIndex+1))
		return
	case "enter":
		if len(p.renderers.devices) == 0 {
			return
		}
		if err := p.setDraftField(p.pickerField, p.renderers.devices[p.pickerIndex].Location); err != nil {
			p.pickerError = err.Error()
			return
		}
	default:
		return
	}
	p.renderers.cancel()
	p.picker, p.pickerError = "", ""
}
