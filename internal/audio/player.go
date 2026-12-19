package audio

import (
	"context"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/soundfont"
	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/effects"
	"github.com/gopxl/beep/v2/speaker"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/format"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/synth"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/logger"
)

var initSpeakerOnce sync.Once
var initSpeakerErr error
var speakerSampleRate beep.SampleRate

func ensureSpeakerInit(sampleRate beep.SampleRate) error {
	initSpeakerOnce.Do(func() {
		initSpeakerErr = speaker.Init(sampleRate, sampleRate.N(time.Second/10))
		if initSpeakerErr == nil {
			speakerSampleRate = sampleRate
		}
	})
	return initSpeakerErr
}

// Player is the audio playback engine. It wraps a beep stream plus an
// optional synthetic (MIDI/tracker) controller behind a single mutex-guarded
// API used by the UI.
type Player struct {
	effectSettings EffectsSettings
	processor      *effectsProcessor
	completion     *outputCompletion
	remoteMu       sync.Mutex
	remoteCancel   context.CancelFunc
	mu             sync.Mutex
	streamer       beep.StreamSeekCloser
	ctrl           *beep.Ctrl
	output         *beep.Ctrl
	volume         *effects.Volume
	format         beep.Format
	isPaused       bool
	isPlaying      bool
	file           io.Closer
	path           string
	linearVolume   float64
	title          string
	artist         string
	album          string
	coverImage     image.Image
	decoder        *format.Decoder
	tagReader      *format.MetadataReader
	synthCtrl      synth.Controller
	synthActive    bool
	sfPath         string
	cachedSF       *soundfont.SoundFont
	cachedSFPath   string
	trackerBackend string
	tempFiles      []string // temp files to clean up in Close()
}

// NewPlayer creates a Player with the default format decoder and metadata reader.
func NewPlayer() *Player {
	return NewPlayerWithDeps(format.NewDecoder(), format.NewMetadataReader())
}

// NewPlayerWithDeps creates a Player using the supplied decoder and tag reader.
// It is used by tests to inject fakes without touching the real format backends.
func NewPlayerWithDeps(decoder *format.Decoder, tagReader *format.MetadataReader) *Player {
	return &Player{
		isPaused:     true,
		isPlaying:    false,
		linearVolume: 1.0,
		decoder:      decoder,
		tagReader:    tagReader,
	}
}

// isSynthActive returns true when a synthetic (MIDI/tracker) stream is active.
func (p *Player) isSynthActive() bool {
	return p.synthActive && p.synthCtrl != nil
}

// setupStreamer sets the common streamer, ctrl, volume fields after opening audio.
// Must be called with p.mu held (the caller's Open/OpenReader/openURL holds it).
func (p *Player) setupStreamer(streamer beep.StreamSeekCloser, f beep.Format, file io.Closer, path string) {
	p.streamer = streamer
	p.format = f
	p.file = file
	p.isPaused = true
	p.isPlaying = false
	p.path = path
	p.synthActive = false

	p.buildChain(true)
}

// buildChain builds the playback chain around p.streamer — resampled when the
// speaker runs at another rate, then volume control — and stores it in
// p.ctrl/p.volume. Opening a track and seeking both go through here so the two
// paths cannot drift apart. A fresh chain is deliberate: a seek must not keep
// the resampler's buffered samples from before the jump. Caller must hold p.mu.
func (p *Player) buildChain(paused bool) {
	p.ctrl = &beep.Ctrl{
		Streamer: resampleIfNeeded(p.streamer, p.format),
		Paused:   paused,
	}

	p.volume = &effects.Volume{
		Streamer: p.ctrl,
		Base:     2,
		Silent:   false,
	}

	p.applyLinearVolumeLocked()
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
	p.cancelRemote()
	logger.Debug("Player.Open", "path", RedactSource(path))

	if LooksLikeRemoteSource(path) {
		return p.openURL(ctx, path)
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	// #nosec G304,G703 -- path is the user's own audio file being opened for playback.
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open file: %w", err)
	}

	ext, detectErr := p.decoder.DetectFormatByMagic(file)
	synthExt := ext
	if detectErr != nil {
		synthExt = filepath.Ext(path)
	}

	if isSyntheticFormat(synthExt) {
		_ = file.Close()
		logger.Info("Detected synthetic format", "path", path, "ext", synthExt)
		return p.openSynthetic(path, synthExt)
	}

	// Release the previous track before opening the next one.
	_ = p.closeStreamer()

	if _, seekErr := file.Seek(0, io.SeekStart); seekErr != nil {
		_ = file.Close()
		return fmt.Errorf("file seek: %w", seekErr)
	}

	streamer, format, err := p.decoder.Decode(file, path)
	if err != nil {
		_ = file.Close()
		return err
	}

	if err := ensureSpeakerInit(format.SampleRate); err != nil {
		_ = streamer.Close()
		_ = file.Close()
		return fmt.Errorf("speaker init failed: %w", err)
	}

	// Resampling happens inside the playback chain; see resampleIfNeeded.
	logger.Info("Audio file opened", "path", path, "format", format.SampleRate)

	p.setupStreamer(streamer, format, file, path)

	p.readTags(path)

	return nil
}

// closeStreamer stops playback and closes the file/streamer resources. Caller must hold p.mu.
func (p *Player) closeStreamer() error {
	p.detachOutput()
	var err error
	if p.synthCtrl != nil {
		err = p.synthCtrl.Close()
		p.synthCtrl = nil
	}
	p.synthActive = false

	if p.streamer != nil {
		// The streamer owns its decoder subprocess and its reader goroutine, so
		// dropping the reference without closing it leaks both.
		_ = p.streamer.Close()
		p.streamer = nil
	}
	if p.file != nil {
		_ = p.file.Close()
		p.file = nil
	}
	p.ctrl = nil
	p.volume = nil
	p.processor = nil
	return err
}

// Play starts or resumes playback.
func (p *Player) Play() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.isSynthActive() {
		logger.Debug("Synth play")
		return p.playSynthetic()
	}

	if p.streamer == nil || p.volume == nil {
		return fmt.Errorf("player not initialized")
	}

	speaker.Lock()
	p.ctrl.Paused = false
	speaker.Unlock()

	logger.Debug("Audio play/resume")
	p.attachOutput(p.ctrl, false)
	p.isPlaying = true
	p.isPaused = false
	return nil
}

// resampleIfNeeded wraps the streamer with beep.ResampleRatio when the
// source sample rate differs from the speaker's hardware sample rate.
// The beep speaker is initialized once (at the first song's rate) and
// cannot be re-initialized; without resampling, a rate mismatch causes
// incorrect pitch and playback speed.
//
// The original streamer (p.streamer) is kept as-is for seeking; the
// resampled wrapper is used only in the Ctrl → Volume playback chain.
func resampleIfNeeded(s beep.Streamer, f beep.Format) beep.Streamer {
	if speakerSampleRate == 0 || f.SampleRate == speakerSampleRate {
		return s
	}
	ratio := float64(f.SampleRate) / float64(speakerSampleRate)
	logger.Info("Resampling audio",
		"from", f.SampleRate,
		"to", speakerSampleRate,
		"ratio", ratio,
	)
	return beep.ResampleRatio(4, ratio, s)
}

// Pause pauses playback.
func (p *Player) Pause() {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.isSynthActive() {
		logger.Debug("Synth pause")
		speaker.Lock()
		p.synthCtrl.Pause()
		if p.output != nil {
			p.output.Paused = true
		}
		speaker.Unlock()
		p.isPaused = true
		return
	}

	if p.ctrl == nil {
		return
	}
	logger.Debug("Audio pause")
	speaker.Lock()
	p.ctrl.Paused = true
	if p.output != nil {
		p.output.Paused = true
	}
	speaker.Unlock()
	p.isPaused = true
}

// Resume resumes playback after a pause.
func (p *Player) Resume() {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.isSynthActive() {
		logger.Debug("Synth resume")
		_ = p.playSynthetic()
		return
	}

	if p.ctrl == nil {
		return
	}
	logger.Debug("Audio resume")
	speaker.Lock()
	p.ctrl.Paused = false
	if p.output != nil {
		p.output.Paused = false
	}
	speaker.Unlock()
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

// RewindMayBlock reports whether an automatic rewind can block on decoder I/O.
func (p *Player) RewindMayBlock() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	stream, ok := p.streamer.(interface{ RewindMayBlock() bool })
	return ok && stream.RewindMayBlock()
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
		if wasAttached {
			p.attachOutput(p.synthCtrl.Streamer(), !wasPlaying)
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
			p.attachOutput(p.ctrl, !wasPlaying)
			p.isPlaying = true
			p.isPaused = !wasPlaying
		}
		return fmt.Errorf("seek to %v: %w", position, err)
	}

	// Rebuild the chain so the resampler starts at the new position instead of
	// replaying the samples it buffered before the seek.
	p.buildChain(!wasPlaying)

	if wasAttached {
		p.attachOutput(p.ctrl, !wasPlaying)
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
	p.cancelRemote()
	p.mu.Lock()
	defer p.mu.Unlock()

	logger.Debug("Player.Close")
	err := p.closeStreamer()
	p.isPaused = true
	p.path = ""

	// Clean up any temp files created by OpenReader
	for _, tmpPath := range p.tempFiles {
		logger.Debug("Removing temp file", "path", tmpPath)
		_ = os.Remove(tmpPath)
	}
	p.tempFiles = nil

	// Release the cached SoundFont — it is only needed during MIDI playback.
	p.cachedSF = nil
	p.cachedSFPath = ""

	return err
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
