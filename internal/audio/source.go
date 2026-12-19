package audio

import (
	"context"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"

	"github.com/gopxl/beep/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/format"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/soundfont"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/synth"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/logger"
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
	tagReader      *format.MetadataReader
	synthCtrl      synth.Controller
	synthRate      beep.SampleRate
	synthActive    bool
	sfPath         string
	cachedSF       *soundfont.SoundFont
	cachedSFPath   string
	trackerBackend string
	tempFiles      []string // temp files to clean up in close()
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
	if err := ctx.Err(); err != nil {
		return err
	}
	if audiourl.IsHTTP(path) {
		return p.openURL(ctx, path)
	}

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

	if format.IsSyntheticFormat(synthExt) {
		_ = file.Close()
		logger.Info("Detected synthetic format", "path", path, "ext", synthExt)
		return p.openSynthetic(path, synthExt)
	}

	if _, seekErr := file.Seek(0, io.SeekStart); seekErr != nil {
		_ = file.Close()
		return fmt.Errorf("file seek: %w", seekErr)
	}

	streamer, format, err := p.decoder.Decode(file, path)
	if err != nil {
		_ = file.Close()
		return err
	}

	logger.Info("Audio file opened", "path", path, "format", format.SampleRate)

	p.setupStreamer(streamer, format, file, path)

	if p.tagReader != nil {
		p.readTags(path)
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
