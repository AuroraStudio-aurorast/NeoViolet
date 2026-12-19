package ui

import (
	"image"
	"os"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/progress"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/accent"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/anim"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/app"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/ipc"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/logger"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics/fetch"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/mediactl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

// Global key bindings
var keys = KeyMap{
	PlaybackMode: key.NewBinding(key.WithKeys("m"), key.WithHelp("m", "mode")),
	TabNext: key.NewBinding(
		key.WithKeys("]", "n"),
		key.WithHelp("]", "next tab"),
	),
	TabPrev: key.NewBinding(
		key.WithKeys("[", "p"),
		key.WithHelp("[", "prev tab"),
	),
	Play: key.NewBinding(
		key.WithKeys("space"),
		key.WithHelp("space", "play"),
	),
	Pause: key.NewBinding(
		key.WithKeys("space"),
		key.WithHelp("space", "pause"),
	),
	Next: key.NewBinding(
		key.WithKeys(">", "l"),
		key.WithHelp(">", "next track"),
	),
	Prev: key.NewBinding(
		key.WithKeys("<", "h"),
		key.WithHelp("<", "prev track"),
	),
	VolumeUp: key.NewBinding(
		key.WithKeys("+", "="),
		key.WithHelp("+/=", "volume up"),
	),
	VolumeDown: key.NewBinding(
		key.WithKeys("-"),
		key.WithHelp("-", "volume down"),
	),
	SeekForward: key.NewBinding(
		key.WithKeys("ctrl+f", "right"),
		key.WithHelp("ctrl+f", "seek forward"),
	),
	SeekBackward: key.NewBinding(
		key.WithKeys("ctrl+b", "left"),
		key.WithHelp("ctrl+b", "seek backward"),
	),
	Quit: key.NewBinding(
		key.WithKeys("ctrl+c"),
		key.WithHelp("ctrl+c", "quit"),
	),
	Command: key.NewBinding(
		key.WithKeys(":", "/"),
		key.WithHelp(":", "command mode"),
	),
	NormalMode: key.NewBinding(
		key.WithKeys("esc"),
		key.WithHelp("esc", "normal mode"),
	),
	CycleFocus: key.NewBinding(
		key.WithKeys("tab"),
		key.WithHelp("tab", "cycle focus"),
	),
}

// NewModel subscribes to the host's playback engine and borrows its IPC server.
func NewModel(filePath string, cfg *config.Config, server *ipc.Server, engine *playback.Engine, seek time.Duration) *Model {
	m := newModel(filePath, cfg, engine)
	m.ipcServer = server
	m.events = engine.Subscribe()
	m.pendingSeek = seek
	return m
}

func newModel(filePath string, cfg *config.Config, driver playback.Driver) *Model {
	if cfg == nil {
		cfg = &config.Config{}
	}

	var activeIcons IconSet
	switch cfg.IconTheme {
	case "emoji":
		activeIcons = EmojiIcons
	case "fallback":
		activeIcons = FallbackIcons
	default:
		activeIcons = NerdIcons
	}

	pb := newPlaybackProgress(cfg, nil)
	vb := progress.New(
		progress.WithColors(lipgloss.Color("#af87ff")),
		progress.WithFillCharacters([]rune(cfg.VolumeBar.Fill[0])[0], []rune(cfg.VolumeBar.Fill[1])[0]),
		progress.WithScaled(false),
	)
	vb.ShowPercentage = cfg.VolumeBar.ShowPercentage
	vb.SetWidth(cfg.VolumeBar.Width)

	h := help.New()
	h.ShowAll = false

	ti := textinput.New()
	ti.Prompt = ""
	ti.Placeholder = ""
	ti.EchoMode = textinput.EchoNormal
	ti.CharLimit = 256
	ti.ShowSuggestions = true
	// Free up/down for command history: textinput's defaults bind the
	// suggestion cursor to down/ctrl+n and up/ctrl+p, and "up"/"down" are
	// intercepted in command mode before they ever reach the input.
	ti.KeyMap.NextSuggestion = key.NewBinding(key.WithKeys("ctrl+n"))
	ti.KeyMap.PrevSuggestion = key.NewBinding(key.WithKeys("ctrl+p"))
	ti.SetSuggestions(nil)

	initialFocus := FocusTabBar
	if filePath != "" {
		initialFocus = FocusFooter
	}

	m := &Model{
		driver: driver,
		pages:  newPageState(),
		Audio: &AudioState{
			Snapshot:   playback.Snapshot{Volume: cfg.DefaultVolume},
			ShowLyrics: true,
		},
		UI: &State{
			Mode:       ModeNormal,
			Focus:      initialFocus,
			SavedFocus: initialFocus,
			Tabs:       []string{"Home", "Playlists", "Effects", "Settings"},
			Width:      80,
			Height:     24,
		},
		Components: &ComponentState{
			ProgressBar:  pb,
			VolumeBar:    vb,
			Help:         h,
			CommandInput: ti,
		},
		Config:      cfg,
		panelMode:   cfg.Lyrics.Panel.Mode,
		Icons:       activeIcons,
		Error:       &MessageState{},
		Info:        &MessageState{},
		Anim:        anim.New(),
		Loading:     filePath != "",
		pendingPath: filePath,
	}

	m.DesktopLyricsEnabled = cfg.DesktopLyrics.Enabled
	m.pages.initSettings(*cfg)

	// Online lyric fetch state: session cache + persisted provider cooldown.
	m.fetchCache = fetch.NewCache()
	if dir, err := config.CacheDir(); err == nil {
		if rl, rlErr := fetch.LoadRateLimit(dir); rlErr == nil {
			m.fetchRateLimit = rl
		} else {
			logger.Warn("failed to load rate limit state", "err", rlErr)
		}
	}
	if m.fetchRateLimit == nil {
		m.fetchRateLimit = fetch.NewRateLimit()
	}

	m.guiHosted = os.Getenv("TERM_PROGRAM") == "neoviolet-gui"
	m.configurePlayback()
	// Load persisted command history
	loadHistory(m)

	logger.Info("Model created", "iconTheme", cfg.IconTheme, "tickRate", cfg.TickRate)

	syncCommandInputWidth(m)

	return m
}

// Init returns the initial commands for the Bubble Tea program.
func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.waitPlayback(), m.rescanLibrary(), m.loadPlaylists()}

	if blinkCmd, ok := textinput.Blink().(tea.Cmd); ok {
		cmds = append(cmds, blinkCmd)
	}

	if m.pendingPath != "" {
		path := m.pendingPath
		m.pendingPath = ""
		cmds = append(cmds, m.startAudioLoad(path))
	}

	cmds = append(cmds, tea.Tick(time.Second/time.Duration(m.Config.TickRate), func(_ time.Time) tea.Msg {
		return TickMsg{}
	}))

	return tea.Batch(cmds...)
}

// Update handles a Bubble Tea message and returns the next model and command.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	model, cmd := updateDispatcher(m, msg)
	m.pushIPCState(false)
	return model, cmd
}

// View renders the current UI state.
//
// Complete alternate-screen frames carry their own row backgrounds in both hosts.
// Loading and too-small frames leave the canvas alone. Only standalone terminals
// pin their default colours; the GUI wrapper owns its canvas and terminal defaults.
func (m *Model) View() tea.View {
	view := renderMainView(m)
	if view.AltScreen {
		view.Content = paintBackground(view.Content, frameBackground(m))
		if !m.isGUI() {
			view.BackgroundColor = uiBackground
			view.ForegroundColor = uiForeground
		}
	}
	return view
}

// Helper methods
func (m *Model) togglePlayback() {
	if m.hasAudioTrack() {
		m.control(playback.Command{Kind: playback.Toggle})
	}
}

// Close releases owned playback resources on every host exit path.
func (m *Model) Close() { m.cleanup() }

func (m *Model) cleanup() {
	if m.exiting {
		return
	}
	if m.scanCancel != nil {
		m.scanCancel()
	}
	m.flushPlaylistSave()
	m.flushSettingsSave()
	m.flushPlaybackSave()
	m.flushDeferredPlaybackPreferences()
	m.exiting = true
	m.cancelLyricRequest()
	if m.events != nil {
		m.events.Close()
	}
	if m.driver != nil {
		m.driver.Close()
	}
	if m.MediaCtl != nil {
		logger.Debug("Cleanup: closing media controller")
		_ = m.MediaCtl.Close()
	}

}

// isGUI returns true when the TUI is running inside the neoviolet-gui
// wrapper (detected via TERM_PROGRAM=neoviolet-gui). In GUI mode,
// accidental quit via Ctrl+C or double-tap q is disabled — the user
// must use :quit / :q to exit gracefully.
func (m *Model) isGUI() bool {
	return m.guiHosted || m.ipcServer != nil
}

// buildPlayState builds a mediactl.PlayState from the current audio state.
func (m *Model) buildPlayState() mediactl.PlayState {
	return app.MediaState(m.presentation())
}
func (m *Model) adjustVolume(delta float64) {
	m.setVolume(m.Audio.Volume + delta)
}

func (m *Model) updatePlaybackState() tea.Cmd {
	m.sampleClock()
	m.Audio.UpdateLyricIndex()
	// The marquee only exists in the one_line footer row; with the panel shown
	// there is nothing to scroll, so skip the bookkeeping entirely.
	if plan := m.layoutPlan(); plan.LyricMode == lyricModeOneLine {
		m.Audio.AdvanceLyricScroll(m.Config.Lyrics.ScrollSpeed, plan.OneLineLyricWidth)
	}
	return m.Components.ProgressBar.SetPercent(m.Audio.Progress)
}

func loadAccentCmd(img image.Image, generation int) tea.Cmd {
	return func() tea.Msg {
		if img == nil {
			return AccentApplyMsg{Generation: generation}
		}
		a, err := accent.FromImage(img)
		if err != nil {
			logger.Debug("Failed to extract accent", "err", err)
			return AccentApplyMsg{Generation: generation}
		}
		return AccentApplyMsg{Accent: &a, Generation: generation}
	}
}

func (m *Model) rebuildProgressBar() {
	pb := newPlaybackProgress(m.Config, m.Accent)
	pb.SetPercent(m.Audio.Progress)
	m.Components.ProgressBar = pb
}
