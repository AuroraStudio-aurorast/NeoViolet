package format

import (
	"encoding/binary"
	"errors"
	"io"
	"math"

	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/wav"
)

func probeWAV(r *probeReader, out *ProbeInfo) bool {
	return inspectWAV(r.at, r.size, out, false)
}

// The WAV decoder sizes buffers from signed chunk sizes and divides by the
// frame stride. Validate these before handing it any untrusted input.
func decodeWAV(r io.ReadSeeker) (beep.StreamSeekCloser, beep.Format, error) {
	size, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, beep.Format{}, err
	}
	at := func(dst []byte, offset int64) bool {
		if _, err := r.Seek(offset, io.SeekStart); err != nil {
			return false
		}
		_, err := io.ReadFull(r, dst)
		return err == nil
	}
	if !inspectWAV(at, size, &ProbeInfo{}, true) {
		return nil, beep.Format{}, errors.New("invalid or truncated WAV header")
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, beep.Format{}, err
	}
	return wav.Decode(r)
}

func inspectWAV(at func([]byte, int64) bool, size int64, out *ProbeInfo, playback bool) bool {
	var header [12]byte
	if !at(header[:], 0) || string(header[:4]) != "RIFF" || string(header[8:]) != "WAVE" {
		return false
	}
	end := min(size, int64(binary.LittleEndian.Uint32(header[4:8]))+8)
	var rate uint32
	var bytes uint64
	dataFound := false
	for offset, count := int64(12), 0; offset+8 <= end && count < probeRecordLimit; count++ {
		var h [8]byte
		if !at(h[:], offset) {
			return false
		}
		n := int64(binary.LittleEndian.Uint32(h[4:]))
		offset += 8
		if n > end-offset || playback && (n > math.MaxInt32 || string(h[:4]) != "data" && n > 64<<20) {
			return false
		}
		switch string(h[:4]) {
		case "fmt ":
			var f [16]byte
			if n >= 16 && at(f[:], offset) {
				rate = binary.LittleEndian.Uint32(f[8:12])
				if playback {
					channels := int(binary.LittleEndian.Uint16(f[2:]))
					stride := int(binary.LittleEndian.Uint16(f[12:]))
					bits := int(binary.LittleEndian.Uint16(f[14:]))
					sampleRate := binary.LittleEndian.Uint32(f[4:])
					if stride == 0 || stride > math.MaxInt16 || stride != channels*(bits/8) || sampleRate == 0 || sampleRate > math.MaxInt32 || n%2 != 0 || binary.LittleEndian.Uint16(f[:]) == 0xfffe && n != 40 {
						return false
					}
				}
			} else {
				return false
			}
		case "data":
			if playback {
				return rate > 0
			}
			dataFound = true
			bytes += uint64(binary.LittleEndian.Uint32(h[4:]))
		}
		offset += n + (n & 1)
	}
	out.Duration = probeDuration(bytes, uint64(rate))
	return rate > 0 && dataFound
}
func probeFLAC(r *probeReader, out *ProbeInfo) bool {
	var magic [4]byte
	if !r.at(magic[:], 0) || string(magic[:]) != "fLaC" {
		return false
	}
	for offset, count := int64(4), 0; count < probeRecordLimit; count++ {
		var h [4]byte
		if !r.at(h[:], offset) {
			return false
		}
		n := int64(h[1])<<16 | int64(h[2])<<8 | int64(h[3])
		offset += 4
		if n > r.size-offset {
			return false
		}
		switch h[0] & 127 {
		case 0:
			var info [34]byte
			if n == 34 && r.at(info[:], offset) {
				bits := binary.BigEndian.Uint64(info[10:18])
				out.Duration = probeDuration(bits&0xfffffffff, bits>>44)
			}
		case 4:
			probeComments(&probeCursor{r: r, pos: offset, end: offset + n}, &out.Metadata)
		}
		offset += n
		if h[0]&128 != 0 {
			return true
		}
	}
	return false
}
