package format

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gopxl/beep/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/synth"
)

// writeProbeFile writes data into a file named name inside a temporary
// directory and probes it. The tracker tests need the file on disk because the
// probe may hand it to an engine that wants a seekable reader.
func writeProbeFile(t *testing.T, name string, data []byte) ProbeInfo {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	// #nosec G703 -- the path is this test's own temporary directory.
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	got, err := NewDecoder().Probe(t.Context(), path)
	if err != nil {
		t.Fatalf("Probe(%s): %v", path, err)
	}
	return got
}

// minimalMODBytes is the shared module fixture, read from the synth package's
// testdata so both packages probe the same bytes.
func minimalMODBytes(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "synth", "testdata", "minimal.mod"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestProbeTrackerFallsBackToBuiltinEngine covers the library showing a length
// for MOD/XM/S3M/IT on a machine with no libopenmpt. There the built-in engine
// is what plays the file, so a scan that stayed silent about the length would
// contradict playback. The library is stubbed out — testing this by unsetting
// an environment variable would only work on a machine that lacks it.
func TestProbeTrackerFallsBackToBuiltinEngine(t *testing.T) {
	data := minimalMODBytes(t)

	openmptDuration = func([]byte) (time.Duration, bool) { return 0, false }
	t.Cleanup(func() { openmptDuration = synth.OpenmptDuration })

	got := writeProbeFile(t, "minimal.mod", data)
	if got.Format != "MOD" {
		t.Fatalf("Format = %q, want MOD", got.Format)
	}
	if got.Duration <= 0 {
		t.Fatalf("Duration = %v, want the built-in engine's duration", got.Duration)
	}
}

// TestProbeTrackerPrefersOpenmpt pins the order: when both engines can read the
// module the library's answer wins, so a scan reports the length of the engine
// "auto" mode actually plays with.
func TestProbeTrackerPrefersOpenmpt(t *testing.T) {
	data := minimalMODBytes(t)
	const libAnswer = 42 * time.Second

	openmptDuration = func([]byte) (time.Duration, bool) { return libAnswer, true }
	t.Cleanup(func() { openmptDuration = synth.OpenmptDuration })

	usedBuiltin := false
	gotrackerDuration = func(context.Context, io.ReadSeeker, string, beep.SampleRate) (time.Duration, bool) {
		usedBuiltin = true
		return time.Second, true
	}
	t.Cleanup(func() { gotrackerDuration = synth.GotrackerDuration })

	if got := writeProbeFile(t, "minimal.mod", data); got.Duration != libAnswer {
		t.Errorf("Duration = %v, want %v from libopenmpt", got.Duration, libAnswer)
	}
	if usedBuiltin {
		t.Error("the built-in engine was consulted even though libopenmpt answered")
	}
}

// The two engines do not agree to the sample and are not required to: on the
// same module libopenmpt reports one tick more than the built-in engine, because
// they emulate the sequence slightly differently. What matters is that a machine
// sees a length matching the engine it will actually play with, which the
// preference test above and the player tests in internal/audio/synth cover.

// TestProbeTrackerFallbackIgnoresMalformedModule pins the failure mode: a file
// with a tracker extension that no engine can read keeps the zero duration the
// scanner already understands, instead of failing the whole scan.
func TestProbeTrackerFallbackIgnoresMalformedModule(t *testing.T) {
	got := writeProbeFile(t, "broken.mod", []byte("M.K. but nothing behind it"))
	if got.Duration != 0 {
		t.Errorf("Duration = %v, want 0 for a module no engine can load", got.Duration)
	}
}
