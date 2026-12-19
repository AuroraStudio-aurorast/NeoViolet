package audio

import (
	"context"
	"fmt"
	"image"
	"io"

	"github.com/gopxl/beep/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/format"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/soundfont"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/synth"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/media"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/media/metadata"
)

// decodedSource owns one decoder or synthesizer and its backing media.
// Its owner serializes access and detaches any output before closing it.
type decodedSource struct {
	streamer       beep.StreamSeekCloser
	format         beep.Format
	file           io.Closer
	path           string
	title          string
	artist         string
	album          string
	coverImage     image.Image
	decoder        *format.Decoder
	withMetadata   bool
	synthCtrl      synth.Controller
	synthRate      beep.SampleRate
	synthActive    bool
	sfPath         string
	cachedSF       *soundfont.SoundFont
	cachedSFPath   string
	trackerBackend string
}

// startPCM returns the native-rate stream before output resampling, effects
// and volume. The source retains ownership. Call with exclusive access to
// the source, including any existing speaker callback.
func (p *decodedSource) startPCM() (beep.Streamer, error) {
	if p.isSynthActive() {
		if err := p.synthCtrl.Play(); err != nil {
			return nil, err
		}
		return p.synthCtrl.Streamer(), nil
	}
	return p.streamer, nil
}

func (p *decodedSource) sourceRate() beep.SampleRate {
	if p.isSynthActive() {
		return p.synthCtrl.Streamer().Format().SampleRate
	}
	return p.format.SampleRate
}

// isSynthActive returns true when a synthetic (MIDI/tracker) stream is active.
func (p *decodedSource) isSynthActive() bool {
	return p.synthActive && p.synthCtrl != nil
}

// setupStreamer records the decoded source without preparing speaker output.
func (p *decodedSource) setupStreamer(streamer beep.StreamSeekCloser, f beep.Format, file io.Closer, path string) {
	p.streamer = streamer
	p.format = f
	p.file = file
	p.path = path
	p.synthActive = false
}

func (p *decodedSource) openPath(ctx context.Context, path string) error {
	input, err := media.Open(ctx, path)
	if err != nil {
		return err
	}
	ext, err := p.decoder.DetectFormatByMagic(input.File())
	if err != nil {
		ext = input.Extension
		if input.Remote && !format.IsSupportedExt(ext) {
			ext = format.MIMETypeToExt(input.MIME)
		}
	}
	return p.openInput(ctx, input, ext, nil)
}

// The source takes ownership even on failure. The preparation caller closes
// it after detaching the decoder, before removing any private cache.
func (p *decodedSource) openInput(ctx context.Context, input *media.Source, ext string, data []byte) error {
	p.file = input
	synthetic := format.IsSyntheticFormat(ext)
	if input.Remote && synthetic {
		return fmt.Errorf("remote playback of %s format is not supported", ext)
	}
	if input.Remote && ext == "" {
		return fmt.Errorf("cannot detect remote audio format")
	}
	if synthetic || ext == ".ape" {
		if err := input.Materialize(ctx, ext); err != nil {
			return err
		}
	}
	if synthetic {
		if err := p.openSynthetic(input.File().Name(), ext); err != nil {
			return err
		}
		p.path = input.Path
		return nil
	}
	stream, spec, err := p.decoder.DecodeContext(ctx, input.Reader(), ext, input.Remote)
	if err != nil {
		return err
	}
	p.setupStreamer(stream, spec, input, input.Path)
	p.title = input.Title
	if p.withMetadata && !input.Remote {
		var info metadata.Info
		if data != nil {
			info = metadata.ReadBytes(data)
		} else {
			info = metadata.Read(input.Path)
		}
		if info.Title != "" {
			p.title = info.Title
		}
		p.artist, p.album, p.coverImage = info.Artist, info.Album, info.Artwork
	}
	return nil
}

func (p *decodedSource) close() error {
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
	// Release the cached SoundFont — it is only needed during MIDI playback.
	p.cachedSF = nil
	p.cachedSFPath = ""

	return err
}
