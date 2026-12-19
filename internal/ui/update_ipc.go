package ui

import (
	"fmt"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/ipc"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/logger"
)

type preferenceReceipt struct {
	id      string
	session uint64
}

func handleIPCEvent(m *Model, event ipc.Event) (tea.Model, tea.Cmd) {
	switch event.Kind {
	case "connected":
		if m.ipcServer != nil && event.Session == m.ipcServer.Session() {
			m.ipcSession = event.Session
			m.ipcAudioPicker = false
			m.ipcSettingsPicker = false
			m.clearNativePicker()
			m.ipcPreferences = false
			m.ipcPreferencesFeedback = false
			m.ipcPreferencesPending = 0
			m.ipcPickerID = ""
			dir, _ := config.Dir()
			m.host.Connect(m.ipcServer, event.Session, m.DesktopLyricsEnabled, dir)
			m.Audio.LastSentLyricSig = ""
		}
	case "disconnected":
		if event.Session == m.ipcSession {
			if m.ipcPreferencesPending != 0 && m.configSave == nil {
				m.Info.SetSuccess("Configuration saved; GUI will update after reconnect", m.Config.Error.Duration)
			}
			m.ipcSession = 0
			m.ipcAudioPicker = false
			m.ipcSettingsPicker = false
			m.clearNativePicker()
			m.ipcPreferences = false
			m.ipcPreferencesFeedback = false
			m.ipcPreferencesPending = 0
			m.ipcPickerID = ""
		}
		m.host.Disconnect(event.Session)
	case "request":
		if m.ipcServer == nil || event.Session != m.ipcSession || event.Session != m.ipcServer.Session() {
			return m, nil
		}
		cmd, err := m.ipcRequest(event.Message)
		if err != nil {
			m.ipcResult(event.Session, event.Message.RequestID, "failed", err.Error())
		} else if event.Message.Type != "file_picked" && event.Message.Type != "set_preference" {
			m.ipcResult(event.Session, event.Message.RequestID, "succeeded", "")
		}
		if event.Message.Type == "quit" {
			m.cleanup()
			return m, tea.Quit
		}
		return m, cmd
	}
	return m, nil
}

func (m *Model) ipcRequest(message ipc.Message) (tea.Cmd, error) {
	switch message.Type {
	case "client_hello":
		if message.Client != "neoviolet-gui" || message.Protocol != 1 {
			return nil, fmt.Errorf("unsupported GUI client")
		}
		m.ipcAudioPicker = slices.Contains(message.Capabilities, "audio_file_picker")
		m.ipcSettingsPicker = slices.Contains(message.Capabilities, "settings_file_picker")
		m.ipcPreferences = slices.Contains(message.Capabilities, "settings_preferences")
		m.ipcPreferencesFeedback = slices.Contains(message.Capabilities, "preferences_feedback")
		m.pushGUIPreferences()
	case "preferences_applied":
		return nil, m.preferencesApplied(message)
	case "file_picked":
		return m.filePicked(message), nil
	case "request_quit":
		return nil, m.requestGUIQuit()
	case "quit":
		return nil, nil
	case "open_picker":
		if message.Purpose != "audio" || !m.ipcAudioPicker || m.pages == nil || m.pages.hasActiveInput() || m.UI.Mode == ModeCommand {
			return nil, fmt.Errorf("finish the current input before opening a file chooser")
		}
		return m.openFilePicker("audio", -1, ""), nil
	case "open_settings":
		return nil, m.openSettingsSection(message.Section)
	case "set_preference":
		return m.saveGUIPreference(message)
	case "desktop_lyrics":
		if message.Enable == nil {
			return nil, fmt.Errorf("enable is required")
		}
		m.setDesktopLyricsEnabled(*message.Enable)
	default:
		return nil, fmt.Errorf("unsupported command: %s", message.Type)
	}
	return nil, nil
}

func (m *Model) ipcResult(session uint64, id, status, message string) {
	if id == "" || m.ipcServer == nil {
		return
	}
	if err := m.ipcServer.SendTo(session, ipc.Message{Type: "result", RequestID: id, Status: status, Error: message}); err != nil {
		logger.Debug("IPC result unavailable", "err", err)
	}
}

// requestGUIQuit decides from live Go state; a paused track still needs confirmation.
func (m *Model) requestGUIQuit() error {
	m.clearNativePicker()
	if m.confirmSettingsQuit() {
		return nil
	}
	if m.ipcSession == 0 {
		return fmt.Errorf("GUI session is unavailable")
	}
	s := m.host.Driver().Snapshot()
	confirm := s.HasTrack || s.Loading || m.Loading
	return m.ipcServer.SendTo(m.ipcSession, ipc.Message{Type: "quit", Dialog: &confirm})
}
