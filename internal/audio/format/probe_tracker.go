package format

import (
	"bytes"
	"context"
	"io"
	"os"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/synth"
)

// Tracker probe loading happens in the engine, so the whole module has to be
// resident. The cap keeps one pathological file from dominating a scan; a
// larger module keeps Duration unknown rather than blocking the library.
const trackerProbeLimit = 64 << 20

// trackerProbeRate is the rate the probe measures a module at. Playback picks
// the speaker's rate, which is the same on the machines this app targets; the
// sample count is rate-independent, so only the final division depends on it.
const trackerProbeRate = 44100

// The two engines are variables so the fallback can be tested without a machine
// that happens to be missing libopenmpt. They mirror playToSpeaker in
// internal/audio: one level of indirection, nothing more.
var (
	openmptDuration   = synth.OpenmptDuration
	gotrackerDuration = synth.GotrackerDuration
)

// probeTracker adds the duration of a tracker module to result.
//
// libopenmpt answers first because it is the engine "auto" mode prefers and it
// covers far more formats. The built-in engine answers second, for the machine
// that has no libopenmpt — there it is what actually plays the file, so a scan
// that stayed silent about the length would contradict playback.
//
// It is best effort: an unsupported or malformed module leaves the zero
// duration the scanner already understands, while context cancellation still
// stops the scan.
func probeTracker(ctx context.Context, file *os.File, size int64, ext string, result *ProbeInfo) error {
	if size <= 0 || size > trackerProbeLimit {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(contextReader{ctx: ctx, r: file}, size))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return nil
	}
	if duration, ok := openmptDuration(data); ok {
		result.Duration = duration
		return nil
	}
	if duration, ok := gotrackerDuration(ctx, bytes.NewReader(data), ext, trackerProbeRate); ok {
		result.Duration = duration
	}
	return nil
}
