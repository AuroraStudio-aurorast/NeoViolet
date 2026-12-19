package ui

import (
	"context"
	"fmt"
	"io"
	"os"
	"sync"

	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/logger"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

// Cancellation closes only the player held here. A worker owns it between
// claimPlayer and deliver, then the UI claims it when accepting the result.
type audioLoad struct {
	rewind        *repeatPlayback
	mu            sync.Mutex
	canceled      bool
	cancelRequest context.CancelFunc
	player        playback.Player
}

func (l *audioLoad) cancel() {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.canceled = true
	cancel := l.cancelRequest
	l.cancelRequest = nil
	player := l.player
	l.player = nil
	l.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if player != nil {
		_ = player.Close()
	}
}

func (l *audioLoad) claimPlayer() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.canceled {
		return false
	}
	l.player = nil
	l.cancelRequest = nil // Accepted playback now owns its request lifetime.
	return true
}

func (l *audioLoad) deliver(msg tea.Msg) tea.Msg {
	var player playback.Player
	switch loaded := msg.(type) {
	case AudioLoadedMsg:
		player = loaded.Player
		loaded.load = l
		msg = loaded
	case repeatRewoundMsg:
		player = loaded.player
	}
	l.mu.Lock()
	if l.canceled {
		l.mu.Unlock()
		if player != nil {
			_ = player.Close()
		}
		return nil
	}
	l.player = player
	l.mu.Unlock()
	return msg
}

func (m *Model) startAudioLoad(path string) tea.Cmd {
	m.pendingLoad.cancel()
	ctx, cancel := context.WithCancel(context.Background())
	load := &audioLoad{cancelRequest: cancel}
	m.pendingLoad = load
	generation := m.loadGeneration
	factory := m.newPlayer
	opts := playback.Options{SoundfontPath: m.Config.SoundfontPath, TrackerBackend: m.Config.TrackerBackend}
	return func() tea.Msg {
		load.mu.Lock()
		canceled := load.canceled
		load.mu.Unlock()
		if canceled {
			return nil
		}
		fmt.Fprint(os.Stdout, "\033]9;4;3;0\a")
		return load.deliver(loadAudioContext(ctx, factory, opts, path, generation))
	}
}

func discardAudioLoaded(msg AudioLoadedMsg) {
	if msg.load != nil {
		msg.load.cancel()
		return
	}
	if msg.Player != nil {
		_ = msg.Player.Close()
	}
}

func loadAudioContext(ctx context.Context, factory playback.PlayerFactory, opts playback.Options, path string, generation int) tea.Msg {
	logger.Info("Loading audio file", "path", audiourl.Redact(path))
	source := playback.Source{Path: path}
	if path == "-" {
		data, err := readStdin()
		if err != nil {
			return AudioLoadFailedMsg{Message: err.Error(), Timer: 180, Generation: generation}
		}
		source = playback.Source{Path: "stdin", Data: data}
	}
	player, err := factory.Prepare(ctx, source, opts)
	if err != nil {
		logger.Error("Failed to load audio", "path", audiourl.Redact(path), "err", err)
		return AudioLoadFailedMsg{Message: fmt.Sprintf("Failed to load audio: %v", err), Timer: 180, Generation: generation}
	}
	return AudioLoadedMsg{Player: player, Path: source.Path, Generation: generation}
}

// readStdin consumes the CLI pipe once. Bubble Tea reads keys from /dev/tty.
func readStdin() ([]byte, error) {
	info, err := os.Stdin.Stat()
	if err != nil {
		return nil, fmt.Errorf("failed to read stdin: %w", err)
	}
	if info.Mode()&os.ModeNamedPipe == 0 && info.Mode()&os.ModeCharDevice != 0 {
		return nil, fmt.Errorf("stdin is a terminal; pipe audio data or provide a file path")
	}
	const maxStdinSize = 500 * 1024 * 1024
	data, err := io.ReadAll(io.LimitReader(os.Stdin, maxStdinSize+1))
	_ = os.Stdin.Close()
	if err != nil {
		return nil, fmt.Errorf("failed to read stdin: %w", err)
	}
	if len(data) > maxStdinSize {
		return nil, fmt.Errorf("stdin input exceeds 500 MB limit")
	}
	return data, nil
}
