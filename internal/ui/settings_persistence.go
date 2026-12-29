package ui

import (
	"encoding/json"
	"fmt"
	"slices"

	"charm.land/bubbles/v2/progress"
	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/catalog"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/ipc"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

type configSaveJob struct {
	receipt       *preferenceReceipt
	preserveDraft bool
	saveDraft     bool
	write         *config.SaveJob
	changed       map[string]bool
	quit          bool
}
type configSavedMsg struct {
	job *configSaveJob
	err error
}

func (p *pageState) initSettings(cfg config.Config) {
	p.draft = cfg.Clone()
	p.baseline = cfg.Clone()
	p.settings = settingsFromConfig(cfg)
	p.changed = map[string]bool{}
	p.dirty = false
	p.baseFormats = slices.Clone(cfg.Lyrics.FormatPriority)
	p.initFormats(cfg.Lyrics.FormatPriority)
}

// Keep the configured selectors in order, including unknown names from
// other versions. Additional registered formats start disabled.
func (p *pageState) initFormats(priority []string) {
	p.formats = slices.Clone(priority)
	for _, name := range append(lyrics.AvailableParsers(), string(lyrics.Online)) {
		if !slices.Contains(p.formats, name) {
			p.formats = append(p.formats, name)
		}
	}
	p.enabled = make([]bool, len(p.formats))
	for i := range priority {
		p.enabled[i] = true
	}
}

func (m *Model) saveSettings(quit bool) tea.Cmd {
	if m.ipcPickerID != "" {
		m.Info.Set("Finish or cancel the file chooser before saving", 90)
		return nil
	}
	if m.configSave != nil {
		if m.configSave.preserveDraft {
			m.configSave.saveDraft = true
		}
		if quit {
			m.configSave.quit = true
		}
		m.Info.Set("Saving configuration…", 90)
		return nil
	}
	candidate := m.Config.Clone()
	changed := map[string]bool{}
	if m.pages != nil && m.pages.dirty {
		values := configValues(candidate)
		draft := configValues(m.pages.draft)
		for key := range m.pages.changed {
			setSettingValue(values, key, settingValue(draft, key))
			changed[key] = true
		}
		data, err := json.Marshal(values)
		if err != nil {
			m.Error.Set(err.Error(), 90)
			return nil
		}
		if err = json.Unmarshal(data, &candidate); err != nil {
			m.Error.Set(err.Error(), 90)
			return nil
		}
	}
	if !changed["default_volume"] {
		candidate.DefaultVolume = m.Audio.Volume
	}
	return m.startConfigSave(candidate, changed, quit)
}

// A path-only edit refreshes mpv for the next open without switching a
// Beep session that has no mpv preference. A backend edit takes priority.
func backendForSave(cfg config.Config, changed map[string]bool, next string) string {
	if changed["playback_backend"] {
		if catalog.StartupOnly(cfg.PlaybackBackend) {
			return ""
		}
		return cfg.PlaybackBackend
	}
	if changed["mpv_path"] && (cfg.PlaybackBackend == catalog.MPV || next == catalog.MPV) {
		return catalog.MPV
	}
	return ""
}

func (m *Model) startConfigSave(candidate config.Config, changed map[string]bool, quit bool) tea.Cmd {
	job := &configSaveJob{changed: changed, quit: quit}
	var backendErr error
	// A configured executable is validated on the save worker even when a
	// session override currently points to a different copy of mpv.
	if name := backendForSave(candidate, changed, m.Audio.NextBackend); name != "" && (name != catalog.MPV || candidate.MPVPath == "") {
		backendErr = m.send(playback.Command{Kind: playback.ValidateBackend, Backend: name, BackendPath: candidate.MPVPath}).Err
	}
	job.write = m.preferences.StartSettings(candidate, func(snapshot config.Config) error {
		if backendErr != nil {
			return backendErr
		}
		var err error
		if changed["soundfont_path"] {
			_, err = parseSetting(pageSetting{key: "soundfont_path"}, snapshot.SoundfontPath)
		}
		if err == nil && (changed["mpv_path"] || changed["playback_backend"] && snapshot.PlaybackBackend == catalog.MPV) && snapshot.MPVPath != "" {
			_, err = validateNativePath("player_binary", snapshot.MPVPath)
		}
		if err == nil && changed["gui.neoviolet_path"] && snapshot.GUI.NeovioletPath != "" {
			_, err = validateNativePath("player_binary", snapshot.GUI.NeovioletPath)
		}
		if err == nil && changed["library.roots"] {
			err = validateLibraryRoots(snapshot.Library.Roots)
		}
		return err
	})
	m.configSave = job
	m.Info.Set("Saving configuration…", max(90, m.Config.Error.Duration))
	return func() tea.Msg { return job.run() }
}

func (job *configSaveJob) run() configSavedMsg {
	return configSavedMsg{job: job, err: job.write.Run()}
}

func (m *Model) finishSettingsSave(msg configSavedMsg) tea.Cmd {
	if m.configSave != msg.job {
		return nil
	}
	m.configSave = nil
	saved, volumeCurrent := m.preferences.FinishSettings(msg.job.write, msg.err, m.Config)
	if msg.err != nil {
		m.Info.Visible = false
		if r := msg.job.receipt; r != nil {
			m.ipcResult(r.session, r.id, "failed", msg.err.Error())
		}
		m.Error.Set(fmt.Sprintf("Save failed: %v", msg.err), max(90, m.Config.Error.Duration))
		return nil
	}
	if saved == nil {
		return nil
	}
	cfg := *saved
	if volumeCurrent && msg.job.changed["default_volume"] {
		m.send(playback.Command{Kind: playback.SetVolume, Volume: cfg.DefaultVolume})
	}
	m.applySavedSettings(cfg, msg.job.changed)
	var backendErr error
	if name := backendForSave(cfg, msg.job.changed, m.Audio.NextBackend); name != "" {
		backendErr = m.send(playback.Command{Kind: playback.SwitchBackend, Backend: name, BackendPath: cfg.MPVPath, NextOnly: true}).Err
	}
	if msg.job.preserveDraft {
		draft, changed := configValues(m.pages.draft), m.pages.changed
		formats, enabled := m.pages.formats, m.pages.enabled
		m.pages.initSettings(cfg)
		for i, f := range m.pages.settings {
			if changed[f.key] {
				_ = m.pages.applyDraftValue(i, settingValue(draft, f.key))
			}
		}
		if changed["lyrics.format_priority"] {
			m.pages.formats, m.pages.enabled = formats, enabled
		}
	} else {
		m.pages.initSettings(cfg)
	}
	revision := m.pushGUIPreferences()
	if r := msg.job.receipt; r != nil {
		m.ipcResult(r.session, r.id, "succeeded", "")
	}
	if backendErr != nil {
		m.Info.Visible = false
		m.Error.Set("Configuration saved but backend unavailable: "+backendErr.Error(), 180)
	} else {
		notice := m.settingsSavedNotice(msg.job.changed, revision)
		if changed := msg.job.changed; (changed["playback_backend"] && catalog.StartupOnly(cfg.PlaybackBackend)) || changed["upnp_device"] || changed["mpd.address"] || changed["mpd.partition"] || changed["mpd.music_dir"] {
			notice += ". Restart NeoViolet to apply playback changes"
		}
		m.Info.SetSuccess(notice, max(90, m.Config.Error.Duration))
	}
	if msg.job.saveDraft {
		return m.saveSettings(msg.job.quit)
	}
	if msg.job.quit {
		if m.playlists.save != nil {
			m.playlists.save.quit = true
			m.playlists.save.settingsQuit = true
			return nil
		}
		return m.quitAfterSavedSettings()
	}
	cmds := []tea.Cmd{}
	if msg.job.changed["library.roots"] {
		cmds = append(cmds, m.rescanLibrary())
	}
	if msg.job.changed["accent.auto_accent"] && cfg.Accent.IsEnabled() && m.Audio.HasPlayer() {
		cmds = append(cmds, loadAccentCmd(m.Audio.Cover, m.activeGeneration))
	}
	if msg.job.changed["lyrics.enabled"] && cfg.Lyrics.Enabled && m.Audio.HasPlayer() && m.Audio.Lyrics == nil {
		cmds = append(cmds, m.loadSettingsLyrics())
	}
	return tea.Batch(cmds...)
}

// Shutdown joins the sole settings writer before the final playback preferences save.
// The worker owns only an immutable snapshot; all model changes stay here.
func (m *Model) flushSettingsSave() {
	for m.configSave != nil {
		job := m.configSave
		msg := job.run()
		job.quit = false
		_ = m.finishSettingsSave(msg)
	}
}
func (m *Model) applySavedSettings(cfg config.Config, changed map[string]bool) {
	*m.Config = cfg
	m.configurePlayback()
	if changed["desktop_lyrics.enabled"] {
		m.setDesktopLyricsEnabled(cfg.DesktopLyrics.Enabled)
		if m.ipcServer != nil && !m.ipcPreferences {
			enabled := cfg.DesktopLyrics.Enabled
			_ = m.ipcServer.SendJSON(ipc.Message{Type: "desktop_lyrics", Enable: &enabled})
		}
	}
	switch cfg.IconTheme {
	case "emoji":
		m.Icons = EmojiIcons
	case "fallback":
		m.Icons = FallbackIcons
	default:
		m.Icons = NerdIcons
	}
	if changed["lyrics.enabled"] {
		m.invalidateLyricRequests()
		m.LyricsFetching = false
		m.Audio.ShowLyrics = cfg.Lyrics.Enabled
	}
	if changed["lyrics.panel.mode"] {
		m.panelMode = cfg.Lyrics.Panel.Mode
	}
	if changed["accent.auto_accent"] {
		m.Accent = nil
	}
	m.rebuildProgressBar()
	volume := progress.New(progress.WithFillCharacters([]rune(cfg.VolumeBar.Fill[0])[0], []rune(cfg.VolumeBar.Fill[1])[0]), progress.WithScaled(false))
	volume.ShowPercentage = cfg.VolumeBar.ShowPercentage
	volume.SetWidth(cfg.VolumeBar.Width)
	volume.SetPercent(m.Audio.Volume)
	m.Components.VolumeBar = volume
	if n := cfg.CommandHistory.Max; n > 0 && len(m.CommandHistory) > n {
		m.CommandHistory = m.CommandHistory[len(m.CommandHistory)-n:]
	}
	m.historyIndex = len(m.CommandHistory)
}

func (m *Model) confirmSettingsQuit() bool {
	if m.playlists.save != nil {
		m.playlists.save.quit = true
		return true
	}
	if m.pages == nil || !m.pages.dirty {
		return false
	}
	if m.configSave != nil {
		m.configSave.quit = true
		return true
	}
	// Preserve navigation on cancellation, but reject selections still in flight
	// before the user makes a save/discard decision.
	if browser := m.pages.browser; browser != nil {
		browser.generation++
		browser.loading = false
	}
	m.pages.quitSettings = true
	m.UI.Mode = ModeNormal
	m.UI.Focus = FocusContent
	if m.Anim != nil {
		m.Anim.Close()
	}
	return true
}
func (m *Model) updateSettingsQuit(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "ctrl+g":
		m.pages.quitSettings = false
	case "s":
		if m.configSave != nil {
			return nil
		}
		m.pages.quitSettings = false
		return m.saveSettings(true)
	case "d":
		m.pages.quitSettings = false
		m.pages.initSettings(*m.Config)
		if m.ipcServer != nil {
			f := false
			_ = m.ipcServer.SendJSON(ipc.Message{Type: "quit", Dialog: &f})
		}
		m.cleanup()
		return tea.Quit
	}
	return nil
}

// A successful :wq keeps its direct GUI exit semantics after other writers finish.
func (m *Model) quitAfterSavedSettings() tea.Cmd {
	if m.confirmSettingsQuit() {
		return nil
	}
	if m.ipcServer != nil {
		f := false
		_ = m.ipcServer.SendJSON(ipc.Message{Type: "quit", Dialog: &f})
	}
	m.cleanup()
	return tea.Quit
}
