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

// Caller holds p.mu. Keep the resampler's buffered frames across pauses,
// and discard them when seeking or replacing the source.
func (p *Player) streamForOutput(source beep.Streamer) beep.Streamer {
	if p.playbackStream == nil {
		p.playbackStream = resampleIfNeeded(source, p.sourceRate(), localSpeaker.sampleRate())
	}
	return p.playbackStream
}

func resampleIfNeeded(s beep.Streamer, from, to beep.SampleRate) beep.Streamer {
	if to == 0 || from == to {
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
	p.detachOutput()
	p.processor = newEffectsProcessor(streamer, p.effectsSampleRateLocked(), p.effectSettings)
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
func (p *Player) detachOutput() bool {
	if p.output == nil {
		return false
	}
	speaker.Lock()
	playing := p.isPlaying && !p.isPaused && (p.completion == nil || !p.completion.ended.Load())
	p.output.Streamer = nil
	p.output = nil
	speaker.Unlock()
	p.completion = nil
	p.isPlaying = false
	return playing
}
