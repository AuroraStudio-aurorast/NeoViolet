// Package pcm exposes device-independent stereo frame reads.
package pcm

import (
	"context"
	"io"
	"os"

	"github.com/gopxl/beep/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/internal/source"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/media"
)

// Options selects the synthesis engines for MIDI and tracker sources.
type Options struct {
	SoundfontPath  string
	TrackerBackend string
}

// Reader owns a sequential stereo source before speaker resampling, DSP
// and master volume. The caller must serialize reads and close the reader.
type Reader struct {
	owner  *source.Source
	source beep.Streamer
	pull   func([][2]float64) (int, bool)
	rate   int
	end    error
}

// Open opens a local file or HTTP(S) URL under the normal download limits.
// The context controls opening only. Close releases any cached media.
func Open(ctx context.Context, path string, opts Options) (*Reader, error) {
	return openPCM(ctx, opts, func(p *source.Source) error { return p.OpenPath(ctx, path) })
}

// OpenBytes opens buffered input. Keep data unchanged until Close.
func OpenBytes(ctx context.Context, data []byte, opts Options) (*Reader, error) {
	return openPCM(ctx, opts, func(p *source.Source) error { return p.OpenBytes(ctx, "stdin", data) })
}

// OpenSource takes ownership of an existing input even when opening fails.
// Remote cache files retain their origin and decoder restrictions.
func OpenSource(ctx context.Context, input *media.Source, opts Options) (*Reader, error) {
	if input == nil {
		return nil, os.ErrInvalid
	}
	return openPCM(ctx, opts, func(p *source.Source) error { return p.OpenInput(ctx, input) })
}

func openPCM(ctx context.Context, opts Options, open func(*source.Source) error) (*Reader, error) {
	p := &source.Source{}
	p.SoundfontPath, p.TrackerBackend = opts.SoundfontPath, opts.TrackerBackend

	if err := open(p); err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		_ = p.Close()
		return nil, err
	}
	src, err := p.Start()
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	r := &Reader{owner: p, source: src, pull: src.Stream, rate: int(p.Rate())}
	if p.IsSynth() {
		r.pull = p.Synth.Streamer().StreamPCM
	}
	return r, nil
}

// SampleRate returns frames per second. Synthesized sources use 44100 Hz
// regardless of the local playback device.
func (r *Reader) SampleRate() int { return r.rate }

// ReadFrames fills dst with left/right samples, checking cancellation before
// each read. A final nonempty block precedes io.EOF or the decoder error.
func (r *Reader) ReadFrames(ctx context.Context, dst [][2]float64) (int, error) {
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
func (r *Reader) Close() error {
	if r.owner == nil {
		return nil
	}
	p := r.owner
	r.owner, r.source, r.pull = nil, nil, nil
	return p.Close()
}

// FrameSeeker is an optional capability of finite, seekable PCM inputs.
// Offsets are absolute native-rate frames. Reads, seeks and Close are serialized
// by the owner. A successful seek clears a prior end-of-stream indication.
type FrameSeeker interface {
	Frames() int
	SeekFrame(context.Context, int) error
}

// Seeker is unavailable for synthesizers with asynchronous seek semantics,
// streams of unknown length, and closed readers.
func (r *Reader) Seeker() (FrameSeeker, bool) {
	if r.owner == nil || r.owner.Stream == nil || r.owner.Stream.Len() <= 0 {
		return nil, false
	}
	return frameSeeker{reader: r, length: r.owner.Stream.Len()}, true
}

type frameSeeker struct {
	reader *Reader
	length int
}

func (s frameSeeker) Frames() int { return s.length }

func (s frameSeeker) SeekFrame(ctx context.Context, frame int) error {
	r := s.reader
	if r.owner == nil {
		return os.ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if frame < 0 || frame > s.length {
		return os.ErrInvalid
	}
	if frame == s.length {
		// Some codecs need a complete frame at the requested seek position.
		r.end = io.EOF
		return nil
	}
	if err := r.owner.Stream.Seek(frame); err != nil {
		return err
	}
	r.end = nil
	return nil
}
