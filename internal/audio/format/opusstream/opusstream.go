// Package opusstream provides a beep.StreamSeekCloser wrapper for Opus audio in Ogg containers.
package opusstream

import (
	"fmt"
	"io"

	"github.com/gopxl/beep/v2"
	"github.com/pion/opus"
	"github.com/pion/opus/pkg/oggreader"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/format/streamcore"
)

// cachedPacket holds one Opus packet's audio data and sample count.
type cachedPacket struct {
	raw     []byte
	samples int
}

// Streamer implements beep.StreamSeekCloser for Opus-encoded audio in OGG.
type Streamer struct {
	streamcore.Core
	packets     []cachedPacket
	decoder     opus.Decoder
	packetIndex int
	preSkip     int
	skip        int
}

// DecodeOGG opens an OGG file containing Opus audio and returns a beep.StreamSeekCloser.
func DecodeOGG(r io.ReadSeeker) (*Streamer, beep.Format, error) {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, beep.Format{}, fmt.Errorf("opus seek: %w", err)
	}

	og, header, err := oggreader.NewWith(r)
	if err != nil {
		return nil, beep.Format{}, fmt.Errorf("opus ogg header: %w", err)
	}

	if header.Channels == 0 {
		return nil, beep.Format{}, fmt.Errorf("opus: zero channels in header")
	}

	var (
		packets        []cachedPacket
		granuleSamples uint64
		preSkip        = uint64(header.PreSkip)
	)

	for {
		packet, pageHeader, err := og.ParseNextPacket()
		if err != nil {
			if err == io.EOF {
				break
			}
			return nil, beep.Format{}, fmt.Errorf("opus read packet: %w", err)
		}

		if len(packet) < 2 {
			continue
		}

		if pageHeader.GranulePosition > granuleSamples {
			granuleSamples = pageHeader.GranulePosition
		}

		// Decode size probe: use a throwaway decoder since we're just counting
		probe := opus.NewDecoder()
		out := make([]int16, 5760) // max 120ms at 48kHz
		n, decodeErr := probe.DecodeToInt16(packet, out)
		if decodeErr != nil || n <= 0 {
			continue
		}

		packets = append(packets, cachedPacket{
			raw:     packet,
			samples: n,
		})
	}

	if len(packets) == 0 {
		return nil, beep.Format{}, fmt.Errorf("opus: no audio packets found")
	}

	// Total samples from granule position minus pre-skip
	totalSamples := -int(header.PreSkip)
	for _, p := range packets {
		totalSamples += p.samples
	}
	if totalSamples <= 0 {
		return nil, beep.Format{}, fmt.Errorf("opus: pre-skip exceeds decoded audio")
	}
	if granuleSamples > preSkip && granuleSamples-preSkip < uint64(totalSamples) {
		totalSamples = int(granuleSamples - preSkip)
	}

	decoder, err := opus.NewDecoderWithOutput(48000, int(header.Channels))
	if err != nil {
		return nil, beep.Format{}, fmt.Errorf("opus create decoder: %w", err)
	}

	channels := int(header.Channels)

	s := &Streamer{
		packets: packets,
		decoder: decoder,
		preSkip: int(header.PreSkip),
		skip:    int(header.PreSkip),
	}
	s.TotalSamples = totalSamples
	s.NumChannels = channels

	f := beep.Format{
		SampleRate:  beep.SampleRate(48000),
		NumChannels: channels,
		Precision:   2,
	}

	return s, f, nil
}

// Stream fills the output buffer with decoded Opus samples.
func (s *Streamer) Stream(samples [][2]float64) (int, bool) {
	if s.Closed.Load() {
		return 0, false
	}

	// The last granule excludes trailing packet padding.
	totalNeeded := min(len(samples), s.TotalSamples-s.Position())
	if totalNeeded <= 0 {
		return 0, false
	}
	totalFilled := 0

	for totalFilled < totalNeeded {
		if s.Pos < s.BufSamples {
			totalFilled += s.CopyToOutput(samples, totalNeeded, totalFilled)
			continue
		}

		if s.packetIndex >= len(s.packets) {
			if totalFilled == 0 {
				return 0, false
			}
			return totalFilled, true
		}

		pkt := s.packets[s.packetIndex]
		out := make([]int16, pkt.samples*s.NumChannels)
		_, err := s.decoder.DecodeToInt16(pkt.raw, out)
		if err != nil {
			s.packetIndex++
			continue
		}

		s.Buf = streamcore.Int16ToFloat64(out, s.NumChannels)
		s.BufSamples = len(s.Buf) / 2
		s.Pos = min(s.skip, s.BufSamples)
		s.skip -= s.Pos
		s.packetIndex++
	}

	return totalFilled, true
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

	_ = s.decoder.Init(48000, s.NumChannels)

	target := samples + s.preSkip
	accum := 0
	for i, pkt := range s.packets {
		if accum+pkt.samples > target {
			s.packetIndex = i
			s.skip = target - accum
			s.CurrentSample.Store(int64(samples))
			s.ResetBuffer()
			return nil
		}
		accum += pkt.samples
	}

	s.packetIndex = len(s.packets)
	s.CurrentSample.Store(int64(s.TotalSamples))
	s.ResetBuffer()
	return nil
}
