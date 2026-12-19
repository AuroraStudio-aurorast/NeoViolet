package synth

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"strings"
	"time"

	"github.com/gopxl/beep/v2"
	"github.com/gotracker/playback/format"
	"github.com/gotracker/playback/mixing"
	"github.com/gotracker/playback/mixing/sampling"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/logger"
)

// TrackerPlayer renders tracker modules (MOD/XM/S3M/IT) via gotracker.
type TrackerPlayer struct {
	baseSynth

	machine      machine.MachineTicker
	songData     song.Data
	userSettings settings.UserSettings

	mixer          mixing.Mixer
	sampler        *sampler.Sampler
	receivedPremix chan *output.PremixData

	renderSamples [][2]float64
	renderPos     int
	renderErr     error

	seekTarget int
	seeking    bool

	songFormat string
}

// errTrackerPanic marks a failure that came from a panic inside the tracker
// engine rather than from an error it returned.
var errTrackerPanic = errors.New("tracker engine panicked")

// guardTracker runs one tracker engine call. The engine aborts with panic() on
// input it cannot handle: its loaders panic on read errors and on sample
// encodings they do not understand, and its effect handlers on commands they
// have no case for. A panic that escapes would take the whole application down
// with it, so it is turned into an ordinary error, with its stack logged.
func guardTracker(op string, fn func() error) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			// The engine's panic values are formatted messages, some of which end
			// in a newline; trim it so the message reads well in the status bar.
			reason := strings.TrimSpace(fmt.Sprint(rec))
			logger.Error("tracker engine panicked", "operation", op, "panic", reason, "stack", string(debug.Stack()))
			err = fmt.Errorf("%w during %s: %s", errTrackerPanic, op, reason)
		}
	}()
	return fn()
}

// NewTrackerPlayer loads a tracker module from disk and creates a player. The
// engine runs behind guardTracker, because loading is where it panics on the
// modules it cannot decode.
func NewTrackerPlayer(path, ext string, sampleRate beep.SampleRate) (*TrackerPlayer, error) {
	var tp *TrackerPlayer
	err := guardTracker("module load", func() error {
		var err error
		tp, err = buildTrackerPlayer(path, ext, sampleRate)
		return err
	})
	if err != nil {
		return nil, err
	}
	return tp, nil
}

// buildTrackerPlayer is NewTrackerPlayer without the panic guard around it.
func buildTrackerPlayer(path, ext string, sampleRate beep.SampleRate) (*TrackerPlayer, error) {
	logger.Info("Creating tracker player", "path", path, "ext", ext, "sampleRate", sampleRate)

	// #nosec G304 -- path is the user's own tracker module being loaded.
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open tracker file: %w", err)
	}
	defer func() { _ = file.Close() }()

	songFmtKey := formatKeyFromExt(ext)
	feats := []feature.Feature{
		feature.UseNativeSampleFormat(true),
		feature.IgnoreUnknownEffect{Enabled: true},
		feature.SongLoop{Count: 0},
	}
	songData, songFmt, err := format.LoadFromReader(songFmtKey, file, feats)
	if err != nil {
		return nil, fmt.Errorf("load tracker module: %w", err)
	}

	var us settings.UserSettings
	_ = songFmt.ConvertFeaturesToSettings(&us, feats)

	mach, err := machine.NewMachine(songData, us)
	if err != nil {
		return nil, fmt.Errorf("create tracker machine: %w", err)
	}

	tp := &TrackerPlayer{
		songData:       songData,
		userSettings:   us,
		mixer:          mixing.Mixer{Channels: 2},
		receivedPremix: make(chan *output.PremixData, 1),
		songFormat:     songFmtKey,
	}
	tp.sampleRate = sampleRate
	tp.isPaused = true
	tp.volumeScale = 1.0

	name := songData.GetName()
	if name != "" {
		tp.title = name
	}
	tp.artist = formatDisplayName(songFmtKey)

	out := sampler.NewSampler(int(sampleRate), 2, 1.0, func(premix *output.PremixData) {
		tp.receivedPremix <- premix
	})
	tp.sampler = out

	if duration, ok := trackerSongDuration(context.Background(), songData, us, sampleRate); ok {
		tp.duration = duration
	}

	tp.machine = mach
	return tp, nil
}

// Stream implements beep.Streamer by rendering the tracker sequence.
func (p *TrackerPlayer) Stream(samples [][2]float64) (n int, ok bool) {
	n, ok = p.StreamPCM(samples)
	if ok {
		// The live mixer expects the final block padded to its full size.
		return len(samples), true
	}
	return n, false
}

// StreamPCM reports only the frames produced by the module.
func (p *TrackerPlayer) StreamPCM(samples [][2]float64) (int, bool) {
	p.mu.Lock()

	if p.closed || p.finished {
		p.mu.Unlock()
		return 0, false
	}
	if p.isPaused && !p.seeking {
		p.mu.Unlock()
		for i := range samples {
			samples[i] = [2]float64{}
		}
		return len(samples), true
	}

	vs := p.volumeScale
	elapsed := p.elapsed
	duration := p.duration

	if p.seeking {
		p.handleSeek(samples, vs, &elapsed, duration)
		return len(samples), true
	}

	p.mu.Unlock()

	n := p.fillSamples(samples, vs, &elapsed, duration)

	p.mu.Lock()
	p.elapsed = elapsed
	p.mu.Unlock()

	return n, true
}

func (p *TrackerPlayer) handleSeek(samples [][2]float64, vs float64, elapsed *time.Duration, duration time.Duration) {
	target := p.seekTarget
	p.seeking = false
	p.mu.Unlock()

	newMach, err := machine.NewMachine(p.songData, p.userSettings)
	if err != nil {
		p.mu.Lock()
		p.finished = true
		p.mu.Unlock()
		return
	}

	newOut := sampler.NewSampler(int(p.sampleRate), 2, 1.0, func(premix *output.PremixData) {
		p.receivedPremix <- premix
	})

	rendered := 0
	for rendered < target {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return
		}
		if p.seeking {
			target = p.seekTarget
			p.seeking = false
			p.mu.Unlock()
			var err error
			newMach, err = machine.NewMachine(p.songData, p.userSettings)
			if err != nil {
				p.mu.Lock()
				p.finished = true
				p.mu.Unlock()
				return
			}
			rendered = 0
			continue
		}
		p.mu.Unlock()

		err := guardTracker("rendering", func() error { return newMach.Tick(newOut) })
		if errors.Is(err, errTrackerPanic) {
			p.mu.Lock()
			p.finished = true
			p.isPlaying = false
			p.mu.Unlock()
			return
		}
		if errors.Is(err, song.ErrStopSong) {
			break
		}
		premix := <-p.receivedPremix
		rendered += premix.SamplesLen
	}

	remainingBeforeTarget := rendered - target
	if remainingBeforeTarget > 0 {
		*elapsed = time.Duration(target) * time.Second / time.Duration(p.sampleRate)
	} else {
		*elapsed = time.Duration(rendered) * time.Second / time.Duration(p.sampleRate)
	}

	p.mu.Lock()
	p.machine = newMach
	p.sampler = newOut
	p.renderSamples = nil
	p.renderPos = 0
	if p.seeking || p.isPaused {
		p.mu.Unlock()
		for i := range samples {
			samples[i] = [2]float64{}
		}
		return
	}
	p.mu.Unlock()

	p.fillSamples(samples, vs, elapsed, duration)

	p.mu.Lock()
	p.elapsed = *elapsed
	p.mu.Unlock()
}

func (p *TrackerPlayer) fillSamples(samples [][2]float64, vs float64, elapsed *time.Duration, duration time.Duration) int {
	for i := range samples {
		if duration > 0 && *elapsed >= duration {
			p.mu.Lock()
			p.finished = true
			p.isPlaying = false
			p.mu.Unlock()
			clear(samples[i:])
			return i
		}

		for p.renderPos >= len(p.renderSamples) {
			p.renderOneTick()
			if p.finished {
				clear(samples[i:])
				return i
			}
		}

		s := p.renderSamples[p.renderPos]
		p.renderPos++

		samples[i][0] = softClip(s[0] * vs)
		samples[i][1] = softClip(s[1] * vs)
		*elapsed += time.Second / time.Duration(p.sampleRate)
	}
	return len(samples)
}

func (p *TrackerPlayer) renderOneTick() {
	err := guardTracker("rendering", func() error { return p.machine.Tick(p.sampler) })
	if err != nil {
		// A failed tick may not publish a premix. Preserve its cause so a
		// consumer can distinguish an incomplete render from normal EOF.
		p.mu.Lock()
		if !errors.Is(err, song.ErrStopSong) {
			p.renderErr = err
		}
		p.finished = true
		p.isPlaying = false
		p.mu.Unlock()
		return
	}

	premix := <-p.receivedPremix
	data := p.mixer.Flatten(premix.SamplesLen, premix.Data, premix.MixerVolume, sampling.Format16BitLESigned)

	sampleCount := len(data) / 4
	p.renderSamples = make([][2]float64, sampleCount)
	for j := 0; j < sampleCount; j++ {
		off := j * 4
		// #nosec G115 -- uint16 bit-pattern reinterpreted as int16; bounded.
		p.renderSamples[j][0] = float64(int16(binary.LittleEndian.Uint16(data[off:off+2]))) / 32768.0
		p.renderSamples[j][1] = float64(int16(binary.LittleEndian.Uint16(data[off+2:off+4]))) / 32768.0 // #nosec G115
	}
	p.renderPos = 0
}

// Err returns the tick failure that stopped rendering.
func (p *TrackerPlayer) Err() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.renderErr
}

// Stop halts tracker playback.
func (p *TrackerPlayer) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	logger.Debug("Tracker player stop")
	p.baseStop()
	p.renderErr = nil
	p.seeking = false
	p.renderSamples = nil
	p.renderPos = 0
}

// Close releases tracker resources.
func (p *TrackerPlayer) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	logger.Debug("Tracker player close")
	p.baseClose()
	p.seeking = false
	return nil
}

// IsPlaying reports whether the tracker player is actively rendering.
func (p *TrackerPlayer) IsPlaying() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.isPlaying && !p.isPaused
}

// Streamer returns the player itself.
func (p *TrackerPlayer) Streamer() Streamer { return p }

// Seek schedules a jump to the given position.
func (p *TrackerPlayer) Seek(pos time.Duration) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	targetSample := int(pos.Seconds() * float64(p.sampleRate))
	if targetSample < 0 {
		targetSample = 0
	}

	logger.Debug("Tracker seek", "position", pos, "targetSample", targetSample)

	p.renderErr = nil
	p.seekTarget = targetSample
	p.seeking = true
	p.elapsed = pos
	p.finished = false
	return nil
}

// Open is unsupported; use NewTrackerPlayer instead.
func (p *TrackerPlayer) Open(_ string) error {
	return fmt.Errorf("tracker player does not support Open, use NewTrackerPlayer")
}

func formatKeyFromExt(ext string) string {
	switch ext {
	case ".mod":
		return "mod"
	case ".xm":
		return "xm"
	case ".s3m":
		return "s3m"
	case ".it":
		return "it"
	default:
		if len(ext) > 1 && ext[0] == '.' {
			return ext[1:]
		}
		return ""
	}
}

func formatDisplayName(key string) string {
	switch key {
	case "mod":
		return "MOD"
	case "xm":
		return "XM"
	case "s3m":
		return "S3M"
	case "it":
		return "IT"
	default:
		return key
	}
}
