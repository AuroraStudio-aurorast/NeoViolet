// Package render produces private, seekable audio for external playback.
package render

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/pcm"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/media"
)

// WAV consumes the acquired input even on failure. The result retains the
// display identity and remote origin, and owns only its private PCM file.
// A positive byte limit includes the header. Zero uses the RIFF limit.
func WAV(ctx context.Context, input *media.Source, opts pcm.Options, limit int64) (*media.Source, error) {
	reader, err := pcm.OpenSource(ctx, input, opts)
	if err != nil {
		return nil, err
	}
	defer func() { _ = reader.Close() }()
	output, err := prepareWAV(ctx, reader, limit)
	if err != nil {
		return nil, err
	}
	output.Path, output.Title, output.Remote = input.Path, input.Title, input.Remote
	output.Extension, output.MIME = ".wav", "audio/wav"
	return output, nil
}

func prepareWAV(ctx context.Context, r *pcm.Reader, limit int64) (*media.Source, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	input, err := media.NewWAV()
	if err != nil {
		return nil, err
	}
	if err = errors.Join(writeWAV(ctx, input.File(), r, limit), ctx.Err()); err != nil {
		return nil, errors.Join(err, input.Close())
	}
	return input, nil
}

func writeWAV(ctx context.Context, f *os.File, r *pcm.Reader, limit int64) error {
	const frameBytes = 4 // stereo PCM16
	var h [44]byte
	if limit != 0 && limit < int64(len(h)) {
		return fmt.Errorf("rendered WAV exceeds %d byte limit", limit)
	}
	const riffOverhead = uint32(len(h) - 8)
	rate := r.SampleRate()
	if rate <= 0 || rate > math.MaxUint32/frameBytes {
		return fmt.Errorf("invalid WAV sample rate %d", rate)
	}
	// Reserve the header until we know the actual number of decoded frames.
	if _, err := f.Seek(int64(len(h)), io.SeekStart); err != nil {
		return err
	}
	var frames [4096][2]float64
	var block [len(frames) * frameBytes]byte
	var size uint32
	for {
		n, err := r.ReadFrames(ctx, frames[:])
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if n <= 0 || n > len(frames) {
			return fmt.Errorf("invalid PCM frame count %d", n)
		}
		if limit != 0 && int64(len(h))+int64(size)+int64(n)*frameBytes > limit {
			return fmt.Errorf("rendered WAV exceeds %d byte limit", limit)
		}
		if uint32(n)*frameBytes > math.MaxUint32-riffOverhead-size {
			return errors.New("audio exceeds RIFF WAV size limit")
		}
		for i, frame := range frames[:n] {
			for ch, sample := range frame {
				if math.IsNaN(sample) {
					sample = 0
				}
				v := int16(math.Round(max(-32768, min(32767, sample*32768))))
				// #nosec G115 -- preserve the signed sample's two's-complement bits.
				binary.LittleEndian.PutUint16(block[i*frameBytes+ch*2:], uint16(v))
			}
		}
		if _, err := f.Write(block[:n*frameBytes]); err != nil {
			return err
		}
		size += uint32(n) * frameBytes
	}

	copy(h[:], "RIFF")
	put := binary.LittleEndian.PutUint32
	put(h[4:], size+riffOverhead)
	copy(h[8:], "WAVEfmt ")
	put(h[16:], 16)
	h[20], h[22] = 1, 2 // PCM, stereo
	put(h[24:], uint32(rate))
	put(h[28:], uint32(rate)*frameBytes)
	h[32], h[34] = frameBytes, 16
	copy(h[36:], "data")
	put(h[40:], size)
	_, err := f.WriteAt(h[:], 0)
	return err
}
