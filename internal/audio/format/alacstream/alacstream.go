// Package alacstream provides a beep.StreamSeekCloser wrapper for ALAC audio.
package alacstream

import (
	"fmt"
	"io"
	"math"

	"github.com/gopxl/beep/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/format/alac"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/format/mp4"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/format/streamcore"
)

// Streamer implements beep.StreamSeekCloser for ALAC-encoded audio in M4A/MP4.
type Streamer struct {
	streamcore.Core
	reader     io.ReadSeeker
	track      *mp4.ALACTrack
	decoder    *alac.Decoder
	sampleSize int
	nextFrame  uint32
	skip       int
}

// DecodeM4A opens an M4A file and returns a beep.StreamSeekCloser for the ALAC track.
func DecodeM4A(reader io.ReadSeeker) (*Streamer, beep.Format, error) {
	dmx := mp4.NewDemuxer(reader)
	track, err := dmx.FindALACTrack()
	if err != nil {
		return nil, beep.Format{}, fmt.Errorf("m4a: find alac track: %w", err)
	}

	if track.SampleCount == 0 {
		return nil, beep.Format{}, fmt.Errorf("m4a: no samples in alac track")
	}

	decoder, err := alac.NewDecoder(track.MagicCookie)
	if err != nil {
		return nil, beep.Format{}, fmt.Errorf("m4a: create alac decoder: %w", err)
	}
	decoder.SetNumChannels(int(track.Channels))

	sampleRate := beep.SampleRate(track.SampleRate)
	if sampleRate == 0 {
		sampleRate = beep.SampleRate(decoder.SampleRate())
	}

	totalSamples := uint64(decoder.MaxSamplesPerFrame) * uint64(track.SampleCount)
	if track.TotalDuration > 0 && int(track.TimeScale) == int(sampleRate) {
		totalSamples = min(totalSamples, track.TotalDuration)
	}
	if totalSamples > math.MaxInt {
		return nil, beep.Format{}, fmt.Errorf("m4a: track too long")
	}

	s := &Streamer{
		reader:     reader,
		track:      track,
		decoder:    decoder,
		sampleSize: int(track.SampleSize),
	}
	s.TotalSamples = int(totalSamples)
	s.NumChannels = int(track.Channels)

	f := beep.Format{
		SampleRate:  sampleRate,
		NumChannels: int(track.Channels),
		Precision:   2,
	}

	return s, f, nil
}

// Stream reads audio samples into the provided buffer.
func (s *Streamer) Stream(samples [][2]float64) (int, bool) {
	if s.Closed.Load() {
		return 0, false
	}

	totalNeeded := len(samples)
	totalFilled := 0

	for totalFilled < totalNeeded {
		if s.Pos < s.BufSamples {
			totalFilled += s.CopyToOutput(samples, totalNeeded, totalFilled)
			continue
		}

		// The final packet can be shorter than MaxSamplesPerFrame. Track
		// packets separately from the number of PCM frames already returned.
		if int(s.nextFrame) >= len(s.track.SampleSizes) {
			if totalFilled == 0 {
				return 0, false
			}
			return totalFilled, true
		}

		pcm, err := s.decodeFrame(s.nextFrame)
		if err != nil || len(pcm) == 0 {
			if totalFilled == 0 {
				return 0, false
			}
			return totalFilled, true
		}

		s.Buf = pcmToFloat64(pcm, s.NumChannels, s.sampleSize)
		s.BufSamples = len(s.Buf) / 2
		s.nextFrame++
		s.Pos = min(s.skip, s.BufSamples)
		s.skip = 0
	}

	return totalFilled, true
}

func (s *Streamer) decodeFrame(index uint32) ([]byte, error) {
	raw, err := s.track.ReadSample(s.reader, index)
	if err != nil {
		return nil, err
	}
	return s.decoder.Decode(raw), nil
}

// pcmToFloat64 converts little-endian PCM bytes to float64 samples in [-1, 1].
// Unlike streamcore.Int16ToFloat64, it handles 8/16/24/32-bit raw sample
// sizes and cannot go through the shared int16 path without precision loss.
func pcmToFloat64(pcm []byte, numChannels, sampleSize int) []float64 {
	bytesPerSample := sampleSize / 8
	if bytesPerSample == 0 {
		bytesPerSample = 2
	}
	frameSize := bytesPerSample * numChannels
	if frameSize == 0 {
		return nil
	}
	numFrames := len(pcm) / frameSize
	out := make([]float64, numFrames*2)

	for i := 0; i < numFrames; i++ {
		for ch := 0; ch < numChannels && ch < 2; ch++ {
			sampleStart := i*frameSize + ch*bytesPerSample
			var sample int32
			switch bytesPerSample {
			case 1:
				sample = int32(pcm[sampleStart]) - 128
				sample <<= 8
			case 2:
				lo := int16(pcm[sampleStart])
				hi := int16(pcm[sampleStart+1])
				sample = int32(lo | hi<<8)
			case 3:
				sample = int32(pcm[sampleStart]) | int32(pcm[sampleStart+1])<<8 | int32(pcm[sampleStart+2])<<16
				if sample&0x800000 != 0 {
					sample |= ^0xffffff
				}
			case 4:
				sample = int32(pcm[sampleStart]) | int32(pcm[sampleStart+1])<<8 |
					int32(pcm[sampleStart+2])<<16 | int32(pcm[sampleStart+3])<<24
			}
			out[i*2+ch] = float64(sample) / float64(int32(1)<<(sampleSize-1))
		}
		if numChannels == 1 {
			out[i*2+1] = out[i*2]
		}
	}
	return out
}

// Seek moves the stream position to the given sample.
func (s *Streamer) Seek(samples int) error {
	if s.Closed.Load() {
		return fmt.Errorf("streamer is closed")
	}
	if samples < 0 {
		samples = 0
	}
	if samples > s.TotalSamples {
		samples = s.TotalSamples
	}
	size := int(s.decoder.MaxSamplesPerFrame)
	// #nosec G115 -- packet index is bounded by the track's sample count.
	s.nextFrame = uint32(samples / size)
	s.skip = samples % size
	s.CurrentSample.Store(int64(samples))
	s.ResetBuffer()
	return nil
}
