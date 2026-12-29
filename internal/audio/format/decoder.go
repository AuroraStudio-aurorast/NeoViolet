// Package format provides audio format detection and decoding.
package format

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/flac"
	"github.com/gopxl/beep/v2/vorbis"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/synth"
)

// Decoder detects and decodes audio files by format.
type Decoder struct{}

// NewDecoder returns a new Decoder.
func NewDecoder() *Decoder {
	return &Decoder{}
}

// Format probe infrastructure

// Probe inspects raw bytes and reports whether it recognizes the format.
// It returns the extension and true on match; otherwise "", false.
type Probe func(buf []byte, n int) (ext string, matched bool)

var (
	ftypProbes  []Probe // MP4 ftyp box content (m4a, etc.)
	oggProbes   []Probe // Ogg container stream type (OpusHead, etc.)
	mpegProbes  []Probe // MPEG sync byte layer detection (MP2, etc.)
	magicProbes []Probe // Raw leading magic bytes (APE, etc.)
)

func registerFTYPProbe(fn Probe)  { ftypProbes = append(ftypProbes, fn) }
func registerOGGProbe(fn Probe)   { oggProbes = append(oggProbes, fn) }
func registerMPEGProbe(fn Probe)  { mpegProbes = append(mpegProbes, fn) }
func registerMagicProbe(fn Probe) { magicProbes = append(magicProbes, fn) }

// Format registration

var formatTable []formatHandler

func registerFormat(h formatHandler) {
	formatTable = append(formatTable, h)
	for _, ext := range h.extensions {
		extLookup[ext] = &formatTable[len(formatTable)-1]
	}
}

// formatHandler describes how to decode one audio format from an io.Reader.
type formatHandler struct {
	extensions       []string
	mimeTypes        []string
	probe            func(*probeReader, *ProbeInfo) bool
	needsFile        bool
	decode           func(r io.Reader) (beep.StreamSeekCloser, beep.Format, error)
	decodeSeeker     func(r io.ReadSeeker) (beep.StreamSeekCloser, beep.Format, error)
	decodeReadCloser func(r io.ReadCloser) (beep.StreamSeekCloser, beep.Format, error)
}

// extLookup maps a file extension (lower-case with dot) to its formatHandler.
var extLookup = make(map[string]*formatHandler)

// IsSupportedExt reports whether ext (lower-case, with the dot, e.g. ".flac")
// has a registered decoder. It reads the same registry registerFormat fills, so
// it cannot drift from the handler registry. Formats recognised by content
// rather than by extension (MIDI, tracker modules) are not reported here.
func IsSupportedExt(ext string) bool {
	_, ok := extLookup[strings.ToLower(ext)]
	return ok
}

func init() {
	// Register built-in (beep) formats.
	// Custom decoder formats (ALAC, Opus, MP2) are registered via init() in their own files.
	registerFormat(formatHandler{
		extensions:       []string{".mp3"},
		mimeTypes:        []string{"audio/mpeg", "audio/mp3"},
		probe:            probeMPEG,
		decodeReadCloser: decodeMP3,
	})
	registerFormat(formatHandler{
		extensions:   []string{".wav"},
		mimeTypes:    []string{"audio/wav", "audio/x-wav", "audio/wave"},
		probe:        probeWAV,
		decodeSeeker: decodeWAV,
	})
	registerFormat(formatHandler{
		extensions: []string{".flac"},
		mimeTypes:  []string{"audio/flac", "audio/x-flac"},
		probe:      probeFLAC,
		decode:     flac.Decode,
	})
	registerFormat(formatHandler{
		extensions:       []string{".ogg", ".oga"},
		mimeTypes:        []string{"audio/ogg", "audio/vorbis", "application/ogg"},
		probe:            probeOgg,
		decodeReadCloser: vorbis.Decode,
	})
}

// detectHeader shares a bounded header and at most one ID3 lookahead across
// library scans, file playback and byte buffers. Only playback falls back to
// the native tracker probe when no signature matches.
func detectHeader(readAt func([]byte, int64) (int, error), playback bool) (string, error) {
	var header [1084]byte
	n, err := readAt(header[:], 0)
	if err != nil && err != io.EOF {
		return "", err
	}
	buf := header[:n]
	if n < 4 {
		return "", fmt.Errorf("file too small to detect format")
	}

	switch {
	case n >= 17 && string(buf[0:17]) == "Extended Module: ":
		return ".xm", nil
	case n >= 4 && string(buf[0:4]) == "IMPM":
		return ".it", nil
	case n >= 48 && string(buf[44:48]) == "SCRM":
		return ".s3m", nil
	case n >= 1084 && isMODSignature(string(buf[1080:1084])):
		return ".mod", nil
	case n >= 3 && string(buf[0:3]) == "ID3":
		if n >= 10 {
			var audio [4]byte
			got, _ := readAt(audio[:], int64(id3AudioOffset(buf)))
			if got >= 2 && audio[0] == 255 && audio[1]&0xe0 == 0xe0 {
				return detectMPEGBySync(audio[:got], got), nil
			}
			for _, p := range magicProbes {
				if ext, ok := p(audio[:got], got); ok {
					return ext, nil
				}
			}
		}
		return ".mp3", nil
	case n >= 2 && buf[0] == 0xFF && (buf[1]&0xE0) == 0xE0:
		ext := detectMPEGBySync(buf, n)
		return ext, nil
	case n >= 12 && string(buf[0:4]) == "RIFF" && string(buf[8:12]) == "WAVE":
		return ".wav", nil
	case n >= 4 && string(buf[0:4]) == "fLaC":
		return ".flac", nil
	case n >= 4 && string(buf[0:4]) == "OggS":
		for _, p := range oggProbes {
			if ext, ok := p(buf, n); ok {
				return ext, nil
			}
		}
		return ".ogg", nil
	case n >= 4 && string(buf[0:4]) == "MThd":
		return ".mid", nil
	case n >= 8 && string(buf[4:8]) == "ftyp":
		for _, p := range ftypProbes {
			if ext, ok := p(buf, n); ok {
				return ext, nil
			}
		}
		return "", fmt.Errorf("unknown ftyp container")
	default:
		for _, p := range magicProbes {
			if ext, ok := p(buf, n); ok {
				return ext, nil
			}
		}
		if playback && synth.OpenmptProbe(buf[:n]) {
			return ".mod", nil
		}
		return "", fmt.Errorf("unknown audio format")
	}
}

func detectMPEGBySync(buf []byte, n int) string {
	for _, probe := range mpegProbes {
		if ext, ok := probe(buf, n); ok {
			return ext
		}
	}
	return ".mp3"
}

// DetectFormatByMagic reads the file header and returns the detected extension.
func (fd *Decoder) DetectFormatByMagic(file *os.File) (string, error) {
	return detectHeader(file.ReadAt, true)
}

// DetectFormatFromBytes uses the same bounded detection as a file.
func (fd *Decoder) DetectFormatFromBytes(data []byte) (string, error) {
	return detectHeader(bytes.NewReader(data).ReadAt, true)
}

// id3AudioOffset returns the byte after an ID3v2 tag and its optional v2.4 footer.
func id3AudioOffset(buf []byte) int {
	size := int(probeSynchsafe(buf[6:10]))
	if buf[3] == 4 && buf[5]&0x10 != 0 {
		size += 10
	}
	return 10 + size
}

// Decode opens a file, detects its format, and returns a stream.
func (fd *Decoder) Decode(file *os.File, path string) (beep.StreamSeekCloser, beep.Format, error) {
	detectedExt, err := fd.DetectFormatByMagic(file)
	if err != nil {
		detectedExt = filepath.Ext(path)
	}

	if _, seekErr := file.Seek(0, io.SeekStart); seekErr != nil {
		return nil, beep.Format{}, fmt.Errorf("%s seek: %w", detectedExt, seekErr)
	}

	return fd.DecodeFromReader(file, detectedExt)
}

// DecodeFromReader decodes audio from a reader using the given extension.
func (fd *Decoder) DecodeFromReader(r io.Reader, ext string) (beep.StreamSeekCloser, beep.Format, error) {
	ext = strings.ToLower(ext)
	h := extLookup[ext]
	if h == nil {
		return nil, beep.Format{}, ErrUnsupportedFormat
	}

	var streamer beep.StreamSeekCloser
	var format beep.Format
	var err error

	switch {
	case h.decodeSeeker != nil:
		rsc, ok := r.(io.ReadSeeker)
		if !ok {
			return nil, beep.Format{}, fmt.Errorf("%s decode requires io.ReadSeeker", ext)
		}
		streamer, format, err = h.decodeSeeker(rsc)
	case h.decodeReadCloser != nil:
		rc, ok := r.(io.ReadCloser)
		if !ok {
			return nil, beep.Format{}, fmt.Errorf("%s decode requires io.ReadCloser", ext)
		}
		streamer, format, err = h.decodeReadCloser(rc)
	default:
		streamer, format, err = h.decode(r)
	}

	if err != nil {
		return nil, beep.Format{}, fmt.Errorf("decode %s: %w", ext, err)
	}

	return streamer, format, nil
}

var modSignatures = map[string]bool{
	"M.K.": true,
	"M!K!": true,
	"FLT4": true,
	"FLT8": true,
	"4CHN": true,
	"6CHN": true,
	"8CHN": true,
	"16CN": true,
	"32CN": true,
	"CD81": true,
	"OKTA": true,
	"OCTA": true,
	"TDZ1": true,
	"TDZ2": true,
	"TDZ3": true,
}

func isMODSignature(sig string) bool {
	return modSignatures[sig]
}

// MIMETypeToExt maps a MIME type (e.g. "audio/mpeg") to a file extension.
func MIMETypeToExt(mime string) string {
	kind, _, _ := strings.Cut(mime, ";")
	kind = strings.TrimSpace(kind)
	for _, handler := range formatTable {
		for _, m := range handler.mimeTypes {
			if strings.EqualFold(kind, m) {
				return handler.extensions[0]
			}
		}
	}
	return ""
}

// NeedsFile reports whether the decoder or synth needs a filesystem path.
func NeedsFile(ext string) bool {
	ext = strings.ToLower(ext)
	if h := extLookup[ext]; h != nil {
		return h.needsFile
	}
	return IsSyntheticFormat(ext)
}

// SupportedFormats lists the file extensions the decoder understands.
func (fd *Decoder) SupportedFormats() []string {
	var exts []string
	for i := range formatTable {
		exts = append(exts, formatTable[i].extensions...)
	}
	exts = append(exts, ".mid", ".midi", ".mod", ".xm", ".s3m", ".it")
	return exts
}

// ErrUnsupportedFormat is returned when a file's format is not recognized.
var ErrUnsupportedFormat = &UnsupportedFormatError{}

// UnsupportedFormatError is the error returned for unknown audio formats.
type UnsupportedFormatError struct{}

func (e *UnsupportedFormatError) Error() string {
	return "unsupported audio format"
}

// MIMETypes returns the registered wire types in preference order.
func MIMETypes(ext string) []string {
	if h := extLookup[strings.ToLower(ext)]; h != nil {
		return append([]string(nil), h.mimeTypes...)
	}
	return nil
}
