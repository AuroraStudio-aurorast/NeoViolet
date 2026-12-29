package delivery

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/wav"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/pcm"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/media"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

func (t *Track) render(ctx context.Context, src playback.Source, opts playback.Options) (*Track, error) {
	var reader *pcm.Reader
	var err error
	if src.Data != nil {
		reader, err = pcm.OpenBytes(ctx, src.Data, pcm.Options(opts))
	} else {
		reader, err = pcm.Open(ctx, src.Path, pcm.Options(opts))
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = reader.Close() }()
	file, err := os.CreateTemp("", "neoviolet-mpd-*.wav")
	if err != nil {
		return nil, err
	}
	release := func() error { return errors.Join(file.Close(), os.Remove(file.Name())) }
	if err := writeWAV(ctx, file, reader); err != nil {
		_ = release()
		return nil, err
	}
	return t.serve(ctx, file, nil, ".wav", release)
}

func writeWAV(ctx context.Context, file *os.File, reader *pcm.Reader) error {
	spec := beep.Format{SampleRate: beep.SampleRate(reader.SampleRate()), NumChannels: 2, Precision: 2}
	var readErr error
	remaining := media.MaxBytes - 44
	stream := beep.StreamerFunc(func(dst [][2]float64) (int, bool) {
		n, err := reader.ReadFrames(ctx, dst)
		remaining -= n * spec.Width()
		if remaining < 0 {
			readErr = errors.New("MPD synthesis exceeds 500 MB cache limit")
			return 0, false
		}
		if err != nil && !errors.Is(err, io.EOF) {
			readErr = err
		}
		return n, n > 0
	})
	// Encode stops on an exhausted streamer without consulting Streamer.Err.
	if err := wav.Encode(file, stream, spec); err != nil {
		return err
	}
	return readErr
}
