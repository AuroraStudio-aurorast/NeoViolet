package audio

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/effects"
	"github.com/gopxl/beep/v2/speaker"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/format"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/logger"
)

// Player is the audio playback engine. It wraps a beep stream plus an
// optional synthetic (MIDI/tracker) controller behind a single mutex-guarded
// API used by the UI.
type Player struct {
	effectSettings EffectsSettings
	processor      *effectsProcessor
	completion     *outputCompletion
	openMu         sync.Mutex
	openCancel     context.CancelFunc
	mu             sync.Mutex
	decodedSource
	playbackStream beep.Streamer
	output         *beep.Ctrl
	volume         *effects.Volume
	isPaused       bool
	isPlaying      bool
	linearVolume   float64
}

// NewPlayer creates a Player with the default format decoder and metadata reader.
func NewPlayer() *Player {
	return NewPlayerWithDeps(format.NewDecoder(), format.NewMetadataReader())
}

// NewPlayerWithDeps creates a Player using the supplied decoder and tag reader.
// It is used by tests to inject fakes without touching the real format backends.
func NewPlayerWithDeps(decoder *format.Decoder, tagReader *format.MetadataReader) *Player {
	return &Player{
		isPaused:      true,
		isPlaying:     false,
		linearVolume:  1.0,
		decodedSource: decodedSource{decoder: decoder, tagReader: tagReader},
	}
}

// SetSoundfontPath configures the SoundFont path used for MIDI playback.
func (p *Player) SetSoundfontPath(sfPath string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sfPath = sfPath
}

// SetTrackerBackend selects the tracker playback backend (auto/gotracker/openmpt).
func (p *Player) SetTrackerBackend(backend string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.trackerBackend = backend
}

// Open loads a local audio file (or remote URL) for playback.
func (p *Player) Open(path string) error {
	return p.OpenContext(context.Background(), path)
}

// OpenContext loads a source and lets callers cancel remote requests and decoding.
func (p *Player) OpenContext(ctx context.Context, path string) error {
	return p.replaceSource(ctx, func(s *decodedSource, ctx context.Context) error { return s.openPath(ctx, path) })
}

func (p *Player) cancelOpen() {
	p.openMu.Lock()
	cancel := p.openCancel
	p.openCancel = nil
	p.openMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Prepare independently so an invalid replacement cannot discard a working
// decoder. Only the playback owner selects a preferred device rate.
func (p *Player) replaceSource(ctx context.Context, open func(*decodedSource, context.Context) error) error {
	p.cancelOpen()
	p.mu.Lock()
	defer p.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	p.openMu.Lock()
	p.openCancel = cancel
	p.openMu.Unlock()
	defer p.cancelOpen()
	next := decodedSource{
		decoder: p.decoder, tagReader: p.tagReader,
		sfPath: p.sfPath, trackerBackend: p.trackerBackend,
		cachedSF: p.cachedSF, cachedSFPath: p.cachedSFPath,
		synthRate: localSpeaker.sampleRate(),
	}
	err := open(&next, ctx)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		_ = next.close()
		return err
	}
	_ = p.closeStreamer()
	p.decodedSource = next
	return nil
}

func (p *Player) closeStreamer() error {
	p.detachOutput()
	p.playbackStream = nil
	p.volume = nil
	p.processor = nil
	p.isPaused = true
	p.path = ""
	return p.decodedSource.close()
}

// Play starts or resumes playback.
func (p *Player) Play() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.streamer == nil && !p.isSynthActive() {
		return fmt.Errorf("player not initialized")
	}
	if err := localSpeaker.start(p.sourceRate()); err != nil {
		return fmt.Errorf("speaker init failed: %w", err)
	}
	if p.output != nil {
		speaker.Lock()
	}
	source, err := p.startPCM()
	if p.output != nil {
		speaker.Unlock()
	}
	if err != nil {
		return err
	}

	logger.Debug("Audio play/resume")
	p.attachOutput(p.streamForOutput(source), false)
	p.isPlaying = true
	p.isPaused = false
	return nil
}

// Pause pauses playback.
func (p *Player) Pause() {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.output == nil {
		return
	}
	speaker.Lock()
	if p.isSynthActive() {
		p.synthCtrl.Pause()
	}
	p.output.Paused = true
	speaker.Unlock()
	p.isPaused = true
}

// Resume resumes playback after a pause.
func (p *Player) Resume() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.output == nil {
		return
	}
	speaker.Lock()
	defer speaker.Unlock()
	if _, err := p.startPCM(); err != nil {
		return
	}
	p.output.Paused = false
	p.isPaused = false
}

// Stop halts playback.
func (p *Player) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.detachOutput()
	if p.isSynthActive() {
		logger.Debug("Synth stop")
		p.synthCtrl.Stop()
		p.playbackStream = nil
		p.isPlaying = false
		p.isPaused = true
		return
	}

	logger.Debug("Audio stop")
	p.isPlaying = false
	p.isPaused = true
}

// Toggle switches between playing and paused.
func (p *Player) Toggle() {
	if p.isSynthActive() {
		if p.isPaused || !p.isPlaying {
			_ = p.Play()
		} else {
			p.Pause()
		}
		return
	}
	if p.isPaused || !p.isPlaying {
		_ = p.Play()
	} else {
		p.Pause()
	}
}

// Seek jumps to the given playback position.
func (p *Player) Seek(position time.Duration) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.isSynthActive() {
		logger.Debug("Synth seek", "position", position)
		wasAttached := p.output != nil
		wasPlaying := p.detachOutput()
		err := p.synthCtrl.Seek(position)
		p.playbackStream = nil
		if wasAttached {
			p.attachOutput(p.streamForOutput(p.synthCtrl.Streamer()), !wasPlaying)
			p.isPlaying = true
			p.isPaused = !wasPlaying
		}
		return err
	}

	if p.streamer == nil || p.path == "" {
		return nil
	}

	targetSamples := int(position.Seconds() * float64(p.format.SampleRate))
	if targetSamples < 0 {
		targetSamples = 0
	}
	totalSamples := p.streamer.Len()
	if targetSamples > totalSamples {
		targetSamples = totalSamples
	}

	wasAttached := p.output != nil
	wasPlaying := p.detachOutput()

	if err := p.streamer.Seek(targetSamples); err != nil {
		if wasAttached {
			p.attachOutput(p.streamForOutput(p.streamer), !wasPlaying)
			p.isPlaying = true
			p.isPaused = !wasPlaying
		}
		return fmt.Errorf("seek to %v: %w", position, err)
	}

	// Rebuild the chain so the resampler starts at the new position instead of
	// replaying the samples it buffered before the seek.
	p.playbackStream = nil

	if wasAttached {
		p.attachOutput(p.streamForOutput(p.streamer), !wasPlaying)
	}
	p.isPlaying = wasAttached
	p.isPaused = !wasPlaying

	return nil
}

// IsPlaying reports whether audio is currently playing.
func (p *Player) IsPlaying() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.isSynthActive() {
		if state, ok := p.synthCtrl.(interface{ IsPlaying() bool }); ok {
			return state.IsPlaying()
		}
	}
	return p.isPlaying && !p.isPaused && (p.completion == nil || !p.completion.ended.Load())
}

// Duration returns the total length of the current track.
func (p *Player) Duration() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.isSynthActive() {
		return p.synthCtrl.Duration()
	}
	if p.streamer == nil {
		return 0
	}
	return p.format.SampleRate.D(p.streamer.Len())
}

// Position returns the current playback position.
func (p *Player) Position() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.isSynthActive() {
		return p.synthCtrl.Position()
	}
	if p.streamer == nil {
		return 0
	}
	return p.format.SampleRate.D(p.streamer.Position())
}

// Close releases the current track and cleans up resources.
func (p *Player) Close() error {
	p.cancelOpen()
	p.mu.Lock()
	defer p.mu.Unlock()

	logger.Debug("Player.Close")
	return p.closeStreamer()
}

// Format returns the sample format of the current stream.
func (p *Player) Format() beep.Format {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.isSynthActive() {
		return p.synthCtrl.Streamer().Format()
	}
	return p.format
}
