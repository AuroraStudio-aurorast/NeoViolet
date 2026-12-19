package ui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/charmbracelet/x/ansi"
)

func renderPlaybackTitle(m *Model, width int) string {
	title := m.Audio.CurrentSong
	if !m.hasAudioTrack() {
		title = strings.TrimSpace(m.Icons.Music + "  No audio loaded")
	} else if artist := m.Audio.Artist; artist != "" && artist != "Unknown Artist" {
		title += footerTextStyle.Render(" · " + artist)
	}
	status := m.playbackStatusLabel()
	room := width - lipgloss.Width(status)
	title = ansi.Truncate(title, max(0, room-2), "…")
	return title + strings.Repeat(" ", max(0, room-lipgloss.Width(title))) + status
}

func (m *Model) playbackStatusLabel() string {
	mode := m.playbackMode()
	icon := m.Icons.Order
	switch mode {
	case config.PlaybackRepeatOne:
		icon = m.Icons.RepeatOne
	case config.PlaybackShuffle:
		icon = m.Icons.Shuffle
	}
	style := footerTextStyle
	if mode != config.PlaybackOrder {
		_, high := playbackColors(m.Accent)
		style = style.Foreground(lipgloss.Color(high.Hex()))
	}
	label := style.Render(icon)
	separator := "  "
	if m.UI.Focus == FocusFooter {
		label += " " + footerTextStyle.Render(playbackModeLabel(mode))
		separator = "  ·  "
	}
	if m.hasAudioTrack() {
		if index := m.session.currentIndex(); index >= 0 {
			position := fmt.Sprintf("%02d / %02d", index+1, len(m.session.entries))
			label += footerTextStyle.Render(separator + position)
		}
	}
	return label
}

func renderPlaybackControls(m *Model, playIcon string, width int) string {
	white := lipgloss.NewStyle().Foreground(lipgloss.Color("15"))
	transport := white.Render(m.Icons.Prev + " " + playIcon + " " + m.Icons.Next)
	volumeStyle, volumeModel := volumeAppearance(m)
	if lipgloss.Width(string(volumeModel.Full)) != 1 {
		volumeModel.Full = '▰'
	}
	if lipgloss.Width(string(volumeModel.Empty)) != 1 {
		volumeModel.Empty = '▱'
	}
	volumeLabel := volumeStyle.Render(m.Icons.Volume + " ")
	room := width - lipgloss.Width(transport) - lipgloss.Width(volumeLabel) - 1
	volumeModel.SetWidth(min(volumeModel.Width(), max(1, room)))
	volume := volumeLabel + volumeModel.ViewAs(m.Audio.Volume)
	gap := max(1, width-lipgloss.Width(transport)-lipgloss.Width(volume))
	return transport + strings.Repeat(" ", gap) + volume
}
