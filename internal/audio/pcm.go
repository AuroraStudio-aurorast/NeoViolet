package audio

import (
	"context"
	"io"
	"os"

	"github.com/gopxl/beep/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/format"
)

// PCMOptions selects the synthesis engines for MIDI and tracker sources.
type PCMOptions struct {
	SoundfontPath  string
	TrackerBackend string
}

// PCMReader owns a sequential stereo source before speaker resampling, DSP
// and master volume. The caller must serialize reads and close the reader.
type PCMReader struct {
	owner  *decodedSource
	source beep.Streamer
	pull   func([][2]float64) (int, bool)
	rate   int
	end    error
}

// OpenPCM opens a local file or HTTP(S) URL under the normal download limits.
// The context controls opening only. Close releases any cached media.
func OpenPCM(ctx context.Context, path string, opts PCMOptions) (*PCMReader, error) {
	return openPCM(ctx, opts, func(p *decodedSource) error { return p.openPath(ctx, path) })
}

// OpenPCMBytes opens buffered input. Keep data unchanged until Close.
func OpenPCMBytes(ctx context.Context, data []byte, opts PCMOptions) (*PCMReader, error) {
	return openPCM(ctx, opts, func(p *decodedSource) error { return p.openBytes(ctx, "stdin", data) })
}

func openPCM(ctx context.Context, opts PCMOptions, open func(*decodedSource) error) (*PCMReader, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p := &decodedSource{decoder: format.NewDecoder()}
	p.sfPath, p.trackerBackend = opts.SoundfontPath, opts.TrackerBackend
	p.synthRate = defaultSynthRate
	if err := open(p); err != nil {
		_ = p.close()
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		_ = p.close()
		return nil, err
	}
	src, err := p.startPCM()
	if err != nil {
		_ = p.close()
		return nil, err
	}
	r := &PCMReader{owner: p, source: src, pull: src.Stream, rate: int(p.sourceRate())}
	if p.isSynthActive() {
		r.pull = p.synthCtrl.Streamer().StreamPCM
	}
	return r, nil
}

// SampleRate returns frames per second. Synthesized sources use 44100 Hz
// regardless of the local playback device.
func (r *PCMReader) SampleRate() int { return r.rate }

// ReadFrames fills dst with left/right samples, checking cancellation before
// each read. A final nonempty block precedes io.EOF or the decoder error.
func (r *PCMReader) ReadFrames(ctx context.Context, dst [][2]float64) (int, error) {
	if r.pull == nil {
		return 0, os.ErrClosed
	}
	if r.end != nil {
		return 0, r.end
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if len(dst) == 0 {
		return 0, nil
	}
	n, ok := r.pull(dst)
	if !ok || n == 0 {
		r.end = r.source.Err()
		if r.end == nil {
			r.end = io.EOF
		}
		if n == 0 {
			return 0, r.end
		}
	}
	return n, nil
}

// Close releases the decoder, synthesis resources and temporary files.
func (r *PCMReader) Close() error {
	if r.owner == nil {
		return nil
	}
	p := r.owner
	r.owner, r.source, r.pull = nil, nil, nil
	return p.close()
}
