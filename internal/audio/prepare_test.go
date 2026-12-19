package audio

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/miditest"
	"github.com/gopxl/beep/v2"
)

func TestPrepareWithoutSpeaker(t *testing.T) {
	unavailable := errors.New("no output device")
	wav := remoteWAV(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(wav)
	}))
	defer server.Close()
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	sf := write("test.sf2", miditest.SF2(nil))
	midi := miditest.SMF(0, 120, []byte{0, 0x90, 60, 100, 0x81, 0x70, 0x80, 60, 0, 0, 255, 47, 0})
	for _, tc := range []struct{ name, path string }{
		{"file", write("test.wav", wav)}, {"url", server.URL + "/test.wav"}, {"stdin", "-"},
		{"tracker", "synth/testdata/minimal.mod"}, {"midi", write("test.mid", midi)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outputMixer(t)
			initCalled := false
			localSpeaker.init = func(beep.SampleRate, int) error {
				initCalled = true
				return unavailable
			}
			p := NewPlayer()
			t.Cleanup(func() { _ = p.Close() })
			p.SetSoundfontPath(sf)
			p.SetTrackerBackend("gotracker")
			var err error
			if tc.path == "-" {
				err = p.OpenReader("stdin", wav)
			} else {
				err = p.Open(tc.path)
			}
			if err != nil {
				t.Fatalf("prepare: %v", err)
			}
			if initCalled || p.Format().SampleRate != 44100 || p.IsPlaying() {
				t.Fatal("expected a prepared, idle 44.1 kHz source")
			}
			if err := p.Play(); !errors.Is(err, unavailable) || p.IsPlaying() {
				t.Fatalf("Play with unavailable device: %v", err)
			}
			// A failed local output must leave the source usable for another consumer.
			source, err := p.startPCM()
			if err != nil {
				t.Fatal(err)
			}
			var frames [4096][2]float64
			n, _ := source.Stream(frames[:])
			for _, frame := range frames[:n] {
				if frame != [2]float64{} {
					return
				}
			}
			t.Fatalf("no signal in %d decoded frames: %v", n, source.Err())
		})
	}
}

func TestPCMReadPreservesTerminalError(t *testing.T) {
	want := errors.New("decoder stopped")
	src := &effectSource{err: want}
	r := PCMReader{source: src, pull: func(dst [][2]float64) (int, bool) {
		dst[0] = [2]float64{.25, .5}
		return 1, false
	}}
	var dst [2][2]float64
	if n, err := r.ReadFrames(t.Context(), dst[:]); n != 1 || err != nil || dst[0] != [2]float64{.25, .5} {
		t.Fatalf("last block = %d, %v, %v", n, err, dst)
	}
	if n, err := r.ReadFrames(t.Context(), dst[:]); n != 0 || !errors.Is(err, want) {
		t.Fatalf("terminal error = %d, %v", n, err)
	}
}

func TestPCMIndependentOfSpeaker(t *testing.T) {
	outputMixer(t)
	if err := localSpeaker.start(48000); err != nil {
		t.Fatal(err)
	}
	r, err := OpenPCM(t.Context(), "synth/testdata/minimal.mod", PCMOptions{TrackerBackend: "gotracker"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if r.SampleRate() != 44100 {
		t.Fatalf("offline rate changed with device: %d", r.SampleRate())
	}
}

func TestFailedPreparationPreservesOpenSource(t *testing.T) {
	p := NewPlayer()
	defer func() { _ = p.Close() }()
	if err := p.OpenReader("original", remoteWAV(t)); err != nil {
		t.Fatal(err)
	}
	duration := p.Duration()
	if err := p.OpenReader("broken", []byte("RIFFxxxxWAVE")); err == nil {
		t.Fatal("truncated replacement was accepted")
	}
	if p.Path() != "original" || p.Duration() != duration || p.Title() != "original" {
		t.Fatal("failed replacement discarded the active source")
	}
	var frames [2][2]float64
	if n, _ := p.streamer.Stream(frames[:]); n != 2 || frames[0][0] != .125 {
		t.Fatal("original decoder no longer usable")
	}
}
