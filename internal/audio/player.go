package audio

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/gopxl/beep/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/internal/source"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/logger"
)

// Player is the audio playback engine. It wraps a beep stream plus an
// optional synthetic (MIDI/tracker) controller behind a single mutex-guarded
// API used by the UI.
type Player struct {
	localOutput
	openMu     sync.Mutex
	openCancel context.CancelFunc
	mu         sync.Mutex
	source     source.Source
}

// NewPlayer creates a Player with the default format decoder and metadata reader.
func NewPlayer() *Player {
	return &Player{
		localOutput: localOutput{isPaused: true, linearVolume: 1},
	}
}

// SetSoundfontPath configures the SoundFont path used for MIDI playback.
func (p *Player) SetSoundfontPath(sfPath string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.source.SoundfontPath = sfPath
}

// SetTrackerBackend selects the tracker playback backend (auto/gotracker/openmpt).
func (p *Player) SetTrackerBackend(backend string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.source.TrackerBackend = backend
}

// UnloadSoundfont releases the cached SoundFont to free memory.
// It is safe to call at any time; the SoundFont will be reloaded
// on the next MIDI playback if needed.
func (p *Player) UnloadSoundfont() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.source.CachedSF != nil {
		logger.Debug("Releasing cached SoundFont")
		p.source.CachedSF = nil
		p.source.CachedSFPath = ""
	}
}

// Open loads a local audio file (or remote URL) for playback.
func (p *Player) Open(path string) error {
	return p.OpenContext(context.Background(), path)
}

// OpenContext loads a source and lets callers cancel remote requests and decoding.
func (p *Player) OpenContext(ctx context.Context, path string) error {
	return p.replaceSource(ctx, func(s *source.Source, ctx context.Context) error { return s.OpenPath(ctx, path) })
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
func (p *Player) replaceSource(ctx context.Context, open func(*source.Source, context.Context) error) error {
	p.cancelOpen()
	p.mu.Lock()
	defer p.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	p.openMu.Lock()
	p.openCancel = cancel
	p.openMu.Unlock()
	defer p.cancelOpen()
	next := source.Source{
		WithMetadata:   true,
		SoundfontPath:  p.source.SoundfontPath,
		TrackerBackend: p.source.TrackerBackend,
		CachedSF:       p.source.CachedSF,
		CachedSFPath:   p.source.CachedSFPath,
		SynthRate:      localSpeaker.sampleRate(),
	}
	err := open(&next, ctx)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		_ = next.Close()
		return err
	}
	_ = p.closeStreamer()
	p.source = next
	return nil
}

func (p *Player) closeStreamer() error {
	p.clearOutput()
	return p.source.Close()
}

// Play starts or resumes playback.
func (p *Player) Play() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.playLocked()
}

func (p *Player) playLocked() error {
	if p.source.Stream == nil && !p.source.IsSynth() {
		return fmt.Errorf("player not initialized")
	}
	if err := localSpeaker.start(p.source.Rate()); err != nil {
		return fmt.Errorf("speaker init failed: %w", err)
	}
	if p.output != nil {
		localSpeaker.lock()
	}
	source, err := p.source.Start()
	if p.output != nil {
		localSpeaker.unlock()
	}
	if err != nil {
		return err
	}

	logger.Debug("Audio play/resume")
	p.attachOutput(source, false)
	p.isPlaying = true
	p.isPaused = false
	return nil
}

// Pause pauses playback.
func (p *Player) Pause() {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.pauseLocked()
}

func (p *Player) pauseLocked() {
	if p.output == nil {
		return
	}
	localSpeaker.lock()
	if p.source.IsSynth() {
		p.source.Synth.Pause()
	}
	p.output.Paused = true
	localSpeaker.unlock()
	p.isPaused = true
}

// Resume resumes playback after a pause.
func (p *Player) Resume() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.output == nil {
		return
	}
	localSpeaker.lock()
	defer localSpeaker.unlock()
	if _, err := p.source.Start(); err != nil {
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
	if p.source.IsSynth() {
		logger.Debug("Synth stop")
		p.source.Synth.Stop()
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
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.isPaused || !p.isPlaying {
		_ = p.playLocked()
	} else {
		p.pauseLocked()
	}
}

// Seek jumps to the given playback position.
func (p *Player) Seek(position time.Duration) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.source.IsSynth() {
		logger.Debug("Synth seek", "position", position)
		wasAttached := p.output != nil
		wasPlaying := p.detachOutput()
		err := p.source.Synth.Seek(position)
		p.playbackStream = nil
		if wasAttached {
			p.attachOutput(p.source.Synth.Streamer(), !wasPlaying)
			p.isPlaying = true
			p.isPaused = !wasPlaying
		}
		return err
	}

	if p.source.Stream == nil || p.source.Name == "" {
		return nil
	}

	targetSamples := int(position.Seconds() * float64(p.source.Spec.SampleRate))
	if targetSamples < 0 {
		targetSamples = 0
	}
	totalSamples := p.source.Stream.Len()
	if targetSamples > totalSamples {
		targetSamples = totalSamples
	}

	wasAttached := p.output != nil
	wasPlaying := p.detachOutput()

	if err := p.source.Stream.Seek(targetSamples); err != nil {
		if wasAttached {
			p.attachOutput(p.source.Stream, !wasPlaying)
			p.isPlaying = true
			p.isPaused = !wasPlaying
		}
		return fmt.Errorf("seek to %v: %w", position, err)
	}

	// Rebuild the chain so the resampler starts at the new position instead of
	// replaying the samples it buffered before the seek.
	p.playbackStream = nil

	if wasAttached {
		p.attachOutput(p.source.Stream, !wasPlaying)
	}
	p.isPlaying = wasAttached
	p.isPaused = !wasPlaying

	return nil
}

// IsPlaying reports whether audio is currently playing.
func (p *Player) IsPlaying() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.source.IsSynth() {
		if state, ok := p.source.Synth.(interface{ IsPlaying() bool }); ok {
			return state.IsPlaying()
		}
	}
	return p.isPlaying && !p.isPaused && (p.completion == nil || !p.completion.ended.Load())
}

// Duration returns the total length of the current track.
func (p *Player) Duration() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.source.IsSynth() {
		return p.source.Synth.Duration()
	}
	if p.source.Stream == nil {
		return 0
	}
	return p.source.Spec.SampleRate.D(p.source.Stream.Len())
}

// Position returns the current playback position.
func (p *Player) Position() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.source.IsSynth() {
		return p.source.Synth.Position()
	}
	if p.source.Stream == nil {
		return 0
	}
	// Some codecs update position directly in the mixer callback.
	if p.output != nil {
		localSpeaker.lock()
		defer localSpeaker.unlock()
	}
	return p.source.Spec.SampleRate.D(p.source.Stream.Position())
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
	if p.source.IsSynth() {
		return p.source.Synth.Streamer().Format()
	}
	return p.source.Spec
}
