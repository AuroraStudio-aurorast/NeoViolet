package mpv

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sync"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/pcm"
)

type renderedWAV struct {
	path   string
	remove func() error
}

func (w *renderedWAV) Path() string { return w.path }
func (w *renderedWAV) Close() error { return w.remove() }

// prepareWAV leaves r with the caller. Close the result after mpv releases it.
func prepareWAV(ctx context.Context, r *pcm.Reader) (*renderedWAV, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp("", "neoviolet-*.wav")
	if err != nil {
		return nil, err
	}
	path := f.Name()
	err = writeWAV(ctx, f, r)
	if err = errors.Join(err, f.Close(), ctx.Err()); err != nil {
		return nil, errors.Join(err, os.Remove(path))
	}
	return &renderedWAV{
		path:   path,
		remove: sync.OnceValue(func() error { return os.Remove(path) }),
	}, nil
}

func writeWAV(ctx context.Context, f *os.File, r *pcm.Reader) error {
	const frameBytes = 4 // stereo PCM16
	var h [44]byte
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
