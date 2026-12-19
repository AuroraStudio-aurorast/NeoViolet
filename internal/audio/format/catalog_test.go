package format

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"strings"
	"testing"
)

func TestFormatCatalog(t *testing.T) {
	for _, entry := range formatTable {
		if entry.probe == nil || len(entry.mimeTypes) == 0 {
			t.Fatalf("incomplete entry %v", entry.extensions)
		}
		for _, ext := range entry.extensions {
			if !IsCandidate(strings.ToUpper(ext)) || !IsSupportedExt(ext) {
				t.Fatalf("missing decoder %q", ext)
			}
		}
		for _, mime := range entry.mimeTypes {
			if got := MIMETypeToExt(strings.ToUpper(mime) + "; charset=binary"); got != entry.extensions[0] {
				t.Fatalf("%s maps to %s", mime, got)
			}
		}
	}
	if !IsCandidate(".MIDI") || IsSupportedExt(".MIDI") || IsCandidate(".txt") || MIMETypeToExt("bad/audio/mpeg") != "" {
		t.Fatal("candidate and decoder contracts disagree")
	}
}

func TestDetectionAcrossLargeID3(t *testing.T) {
	for _, ext := range []string{"ape", "mp2"} {
		// #nosec G304 -- fixed test fixture names only.
		audio, err := os.ReadFile("../../../testdata/test_" + ext + "." + ext)
		if err != nil {
			t.Fatal(err)
		}
		data := make([]byte, 2068)
		copy(data, "ID3\x04\x00\x10\x00\x00\x10\x00")
		data = append(data, audio...)
		got, err := NewDecoder().DetectFormatFromBytes(data)
		if err != nil || got != "."+ext {
			t.Fatalf("buffer = %q, %v", got, err)
		}
		f := writeTempFile(t, data)
		if _, err := f.Seek(11, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		if file, err := NewDecoder().DetectFormatByMagic(f); err != nil || file != got {
			t.Fatalf("file = %q, %v", file, err)
		}
		if pos, err := f.Seek(0, io.SeekCurrent); err != nil || pos != 11 {
			t.Fatal("detection changed cursor")
		}
		info, err := ProbeFile(t.Context(), f.Name())
		if err != nil || info.Format != strings.ToUpper(ext) {
			t.Fatalf("library = %+v, %v", info, err)
		}
	}
}

func TestBadDecoderInputs(t *testing.T) {
	for ext := range extLookup {
		stream, _, err := NewDecoder().DecodeContext(t.Context(), bytes.NewReader([]byte("bad")), ext, false)
		if stream != nil || err == nil {
			t.Fatalf("%s accepted bad data", ext)
		}
	}
	for _, offset := range []int{16, 24, 32, 40} {
		wav := []byte("RIFF\x28\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x04\x00\x00\x00\x00\x10\x00\xf0")
		if offset == 32 {
			binary.LittleEndian.PutUint16(wav[offset:], 0)
		} else {
			binary.LittleEndian.PutUint32(wav[offset:], 0xffffffff)
		}
		if _, _, err := NewDecoder().DecodeContext(t.Context(), bytes.NewReader(wav), ".wav", false); err == nil {
			t.Fatalf("accepted corrupt WAV at %d", offset)
		}
	}
}
