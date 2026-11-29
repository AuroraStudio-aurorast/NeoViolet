package synth

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/gopxl/beep/v2"
	"github.com/gotracker/playback/format"
	"github.com/gotracker/playback/index"
	"github.com/gotracker/playback/player/feature"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/song"
)

// trackerWalkTickBudget caps how many ticks the duration walk may visit. A
// module can loop forever through its own order jumps; playback stops on the
// engine's own loop detection, and this is the second line of defence for the
// probe, which must always come back.
const trackerWalkTickBudget = 4_000_000

// trackerCancelInterval is how often the walk checks for cancellation. The
// check costs an atomic load, so doing it every tick would show up on large
// modules, while doing it never would make a library scan unstoppable.
const trackerCancelInterval = 4096

// trackerFeatures are the engine features the player and the duration probe
// agree on. The probe has to walk the sequence the same way playback does, so
// both get them from here.
func trackerFeatures() []feature.Feature {
	return []feature.Feature{
		feature.UseNativeSampleFormat(true),
		feature.IgnoreUnknownEffect{Enabled: true},
		feature.SongLoop{Count: 0},
	}
}

// bpmTracer observes tempo changes while the machine walks its sequence.
//
// The engine keeps BPM private, and the only way to see it from outside is the
// tracer hook: SetBPM and SlideBPM report the new value through
// TraceValueChangeWithComment. Everything else the tracer is handed is
// discarded — the walk only needs the tempo in force at each tick.
type bpmTracer struct{ bpm int }

func (t *bpmTracer) OutputTraces() {}
func (t *bpmTracer) Close() error  { return nil }

func (t *bpmTracer) SetTracingTick(index.Order, index.Row, int) {}
func (t *bpmTracer) Trace(string)                               {}
func (t *bpmTracer) TraceWithComment(string, string, ...any)    {}
func (t *bpmTracer) TraceValueChange(string, any, any)          {}

func (t *bpmTracer) TraceChannel(index.Channel, string)                            {}
func (t *bpmTracer) TraceChannelWithComment(index.Channel, string, string, ...any) {}
func (t *bpmTracer) TraceChannelValueChange(index.Channel, string, any, any)       {}

func (t *bpmTracer) TraceChannelValueChangeWithComment(index.Channel, string, any, any, string, ...any) {
}

func (t *bpmTracer) TraceValueChangeWithComment(op string, _, newValue any, _ string, _ ...any) {
	if op != "bpm" {
		return
	}
	if bpm, ok := newValue.(int); ok && bpm > 0 {
		t.bpm = bpm
	}
}

// trackerSongDuration walks the whole sequence without rendering it and adds up
// the samples each tick would have produced. It is what the player used to learn its
// length by rendering the whole module; the walk costs a fraction of that.
//
// The walk is exact rather than approximate because it reproduces the engine's
// own accounting: every tick contributes the integer sample count playback
// would generate for it, and the division to a Duration happens once at the
// end. Truncating per tick and summing would drift by tens of milliseconds on a
// few minutes of music.
func trackerSongDuration(ctx context.Context, songData song.Data, us settings.UserSettings, rate beep.SampleRate) (time.Duration, bool) {
	if songData == nil || rate <= 0 {
		return 0, false
	}

	tracer := &bpmTracer{bpm: songData.GetInitialBPM()}
	us.Tracer = tracer

	mach, err := machine.NewMachine(songData, us)
	if err != nil {
		return 0, false
	}

	samplesPerSecond := float64(rate)
	totalSamples := 0
	for ticks := 0; ; ticks++ {
		if ticks%trackerCancelInterval == 0 {
			if ctx.Err() != nil {
				return 0, false
			}
			if ticks >= trackerWalkTickBudget {
				return 0, false
			}
		}
		if err := mach.Advance(); err != nil {
			if errors.Is(err, song.ErrStopSong) {
				break
			}
			return 0, false
		}
		// The tick just advanced is the one playback would render, at the tempo
		// in force after the advance.
		tickDuration := songData.GetTickDuration(tracer.bpm)
		if tickDuration <= 0 {
			return 0, false
		}
		totalSamples += int(samplesPerSecond * tickDuration.Seconds())
	}

	if totalSamples <= 0 {
		return 0, false
	}
	return time.Duration(totalSamples) * time.Second / time.Duration(rate), true
}

// GotrackerDuration reports the length of a tracker module without rendering
// it. ext is the file extension; the bool is false when the extension is not
// the built-in engine's, the module is unusable, or the context is cancelled.
//
// The engine needs a seekable reader, so callers hand over an *os.File or a
// bytes.Reader rather than a stream.
func GotrackerDuration(ctx context.Context, r io.ReadSeeker, ext string, rate beep.SampleRate) (time.Duration, bool) {
	if r == nil || rate <= 0 || !GotrackerSupportsExtension(ext) {
		return 0, false
	}
	var duration time.Duration
	ok := false
	err := guardTracker("duration probe", func() error {
		feats := trackerFeatures()
		songData, songFmt, err := format.LoadFromReader(formatKeyFromExt(strings.ToLower(ext)), r, feats)
		if err != nil {
			return err
		}
		var us settings.UserSettings
		_ = songFmt.ConvertFeaturesToSettings(&us, feats)
		duration, ok = trackerSongDuration(ctx, songData, us, rate)
		return nil
	})
	if err != nil {
		return 0, false
	}
	return duration, ok
}

// trackerFormats are the extensions the built-in tracker engine decodes.
var trackerFormats = map[string]bool{
	".mod": true,
	".xm":  true,
	".s3m": true,
	".it":  true,
}

// GotrackerSupportsExtension reports whether ext is a format the built-in
// tracker engine decodes. The probe and the player's backend routing both use
// it, so the list of extensions lives in one place.
func GotrackerSupportsExtension(ext string) bool {
	ext = strings.ToLower(ext)
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	return trackerFormats[ext]
}
