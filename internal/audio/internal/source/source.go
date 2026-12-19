// Package source owns a decoded or synthesized track independently of output.
package source

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/gopxl/beep/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/format"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/soundfont"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/synth"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/media"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/media/metadata"
)

// Source owns one decoder or synthesizer and its backing media.
// Its owner serializes access and detaches any output before closing it.
type Source struct {
	Stream       beep.StreamSeekCloser
	Spec         beep.Format
	Input        io.Closer
	Name         string
	Tags         metadata.Info
	decoder      format.Decoder
	WithMetadata bool
	Synth        synth.Controller
	SynthRate    beep.SampleRate

	SoundfontPath  string
	CachedSF       *soundfont.SoundFont
	CachedSFPath   string
	TrackerBackend string
}

// Start returns the native-rate stream before output resampling, effects
// and volume. The source retains ownership. Call with exclusive access to
// the source, including any existing speaker callback.
func (p *Source) Start() (beep.Streamer, error) {
	if p.IsSynth() {
		if err := p.Synth.Play(); err != nil {
			return nil, err
		}
		return p.Synth.Streamer(), nil
	}
	return p.Stream, nil
}

// Rate returns native sample frames per second.
func (p *Source) Rate() beep.SampleRate {
	if p.IsSynth() {
		return p.Synth.Streamer().Format().SampleRate
	}
	return p.Spec.SampleRate
}

// IsSynth returns true when a synthetic (MIDI/tracker) stream is active.
func (p *Source) IsSynth() bool {
	return p.Synth != nil
}

// SetStream records the decoded source without preparing speaker output.
func (p *Source) SetStream(streamer beep.StreamSeekCloser, f beep.Format, file io.Closer, path string) {
	p.Stream = streamer
	p.Spec = f
	p.Input = file
	p.Name = path
}

// OpenPath prepares a fresh source. Close it even on failure.
func (p *Source) OpenPath(ctx context.Context, path string) error {
	input, err := media.Open(ctx, path)
	if err != nil {
		return err
	}
	return p.OpenInput(ctx, input)
}

// OpenInput takes ownership of previously acquired media, even on failure.
func (p *Source) OpenInput(ctx context.Context, input *media.Source) error {
	p.Input = input
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := input.Reader().Seek(0, io.SeekStart); err != nil {
		return err
	}
	return p.openInput(ctx, input, format.DetectSource(input), nil)
}

// The source takes ownership even on failure. The preparation caller closes
// it after detaching the decoder, before removing any private cache.
func (p *Source) openInput(ctx context.Context, input *media.Source, ext string, data []byte) error {
	p.Input = input
	synthetic := format.IsSyntheticFormat(ext)
	if input.Remote && synthetic {
		return fmt.Errorf("remote playback of %s format is not supported", ext)
	}
	if input.Remote && ext == "" {
		return fmt.Errorf("cannot detect remote audio format")
	}
	if format.NeedsFile(ext) {
		if err := input.Materialize(ctx, ext); err != nil {
			return err
		}
	}
	if synthetic {
		if err := p.openSynthetic(input.File().Name(), ext); err != nil {
			return err
		}
		p.Name = input.Path
		return nil
	}
	stream, spec, err := p.decoder.DecodeContext(ctx, input.Reader(), ext, input.Remote)
	if err != nil {
		return err
	}
	p.SetStream(stream, spec, input, input.Path)
	p.Tags.Title = input.Title
	if p.WithMetadata && !input.Remote {
		var info metadata.Info
		if data != nil {
			info = metadata.ReadBytes(data)
		} else if file := input.File(); file != nil {
			// A transferred input may have a display name rather than a local path.
			info = metadata.Read(file.Name())
		} else {
			info = metadata.ReadFrom(input.Reader())
		}
		if info.Title != "" {
			p.Tags.Title = info.Title
		}
		p.Tags.Artist, p.Tags.Album, p.Tags.Artwork = info.Artist, info.Album, info.Artwork
	}
	return nil
}

// Close releases a detached decoder before its backing input.
func (p *Source) Close() error {
	var err error
	if p.Synth != nil {
		err = p.Synth.Close()
		p.Synth = nil
	}

	if p.Stream != nil {
		// The streamer owns its decoder subprocess and its reader goroutine, so
		// dropping the reference without closing it leaks both.
		err = errors.Join(err, p.Stream.Close())
		p.Stream = nil
	}
	if p.Input != nil {
		err = errors.Join(err, p.Input.Close())
		p.Input = nil
	}
	// Release the cached SoundFont — it is only needed during MIDI playback.
	p.CachedSF = nil
	p.CachedSFPath = ""
	p.Name = ""
	p.Tags = metadata.Info{}
	p.Spec = beep.Format{}

	return err
}

// OpenBytes prepares borrowed audio. Keep the buffer unchanged until Close.
func (p *Source) OpenBytes(ctx context.Context, name string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	input, err := media.Buffer(name, data)
	if err != nil {
		return err
	}
	ext, err := p.decoder.DetectFormatFromBytes(data)
	if err != nil {
		_ = input.Close()
		return fmt.Errorf("stdin: %w", err)
	}
	return p.openInput(ctx, input, ext, data)
}
