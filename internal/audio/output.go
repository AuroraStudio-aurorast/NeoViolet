package audio

import (
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/effects"
	"github.com/gopxl/beep/v2/speaker"
)

// Only the first Play selects the process-wide output rate. Preparation
// can read the published rate without waiting for device initialization.
type speakerDevice struct {
	once sync.Once
	init func(beep.SampleRate, int) error
	play func(...beep.Streamer)
	rate atomic.Int64
	err  error
}

var localSpeaker = &speakerDevice{init: speaker.Init, play: speaker.Play}

func (d *speakerDevice) start(rate beep.SampleRate) error {
	d.once.Do(func() {
		d.err = d.init(rate, speakerBufferFrames(runtime.GOOS, rate))
		if d.err == nil {
			d.rate.Store(int64(rate))
		}
	})
	return d.err
}

func (d *speakerDevice) sampleRate() beep.SampleRate {
	return beep.SampleRate(d.rate.Load())
}

// localOutput owns the device-rate chain. It borrows the native stream and
// must detach before its owner can seek, replace or release that stream.
type localOutput struct {
	effectSettings EffectsSettings
	processor      *effectsProcessor
	completion     *outputCompletion
	playbackStream beep.Streamer
	output         *beep.Ctrl
	volume         *effects.Volume
	isPaused       bool
	isPlaying      bool
	linearVolume   float64
}

func (p *localOutput) clearOutput() {
	p.detachOutput()
	p.playbackStream = nil
	p.volume = nil
	p.processor = nil
	p.isPaused = true
}

func resampleIfNeeded(s beep.Streamer, from, to beep.SampleRate) beep.Streamer {
	if from == 0 || to == 0 || from == to {
		return s
	}
	return beep.ResampleRatio(4, float64(from)/float64(to), s)
}

func speakerBufferFrames(goos string, rate beep.SampleRate) int {
	if goos == "darwin" {
		// Beep gives half the buffer to AudioQueue. Leave more time for
		// refills during Space switches and foreground app changes.
		return rate.N(250 * time.Millisecond)
	}
	return rate.N(100 * time.Millisecond)
}

// attachOutput submits a fresh control, replacing only this player's previous
// entry. A fresh entry also handles playback after the mixer drained the old one.
// Caller must hold p.mu.
func (p *Player) attachOutput(streamer beep.Streamer, paused bool) {
	p.attach(streamer, p.source.Rate(), p.effectsSampleRateLocked(), paused)
}

func (p *localOutput) attach(streamer beep.Streamer, from, to beep.SampleRate, paused bool) {
	p.detachOutput()
	// Preserve resampler history on pause. Seek and source replacement clear it.
	if p.playbackStream == nil {
		p.playbackStream = resampleIfNeeded(streamer, from, to)
	}
	p.processor = newEffectsProcessor(p.playbackStream, to, p.effectSettings)
	p.volume = &effects.Volume{Streamer: p.processor, Base: 2}
	p.applyLinearVolumeLocked()
	p.completion = &outputCompletion{source: p.volume}
	p.output = &beep.Ctrl{Streamer: p.completion, Paused: paused}
	localSpeaker.play(p.output)
}

// detachOutput waits for the speaker's current Stream call before removing our
// decoder from its chain. Resources can then be closed without an in-flight read.
// Returns whether playback was active at detachment, including completion that
// arrived during the last speaker callback. Caller must hold p.mu.
func (p *localOutput) detachOutput() bool {
	if p.output == nil {
		return false
	}
	localSpeaker.lock()
	playing := p.isPlaying && !p.isPaused && (p.completion == nil || !p.completion.ended.Load())
	p.output.Streamer = nil
	p.output = nil
	localSpeaker.unlock()
	p.completion = nil
	p.isPlaying = false
	return playing
}

// Always acquire the player mutex before entering the mixer. A callback
// must never attempt to take the player mutex.
func (*speakerDevice) lock()   { speaker.Lock() }
func (*speakerDevice) unlock() { speaker.Unlock() }
