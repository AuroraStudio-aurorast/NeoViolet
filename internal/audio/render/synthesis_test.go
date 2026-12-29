package render

import (
	"testing"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/pcm"
)

func TestNativeFirstUnlessSynthesisConfigured(t *testing.T) {
	var opts pcm.Options
	opts.TrackerBackend = "auto"
	if ExplicitSynthesis(".mid", opts) || ExplicitSynthesis(".mod", opts) {
		t.Fatal("auto mode should allow native playback")
	}
	opts.SoundfontPath = "custom.sf2"
	opts.TrackerBackend = "openmpt"
	if !ExplicitSynthesis(".mid", opts) || !ExplicitSynthesis(".midi", opts) || !ExplicitSynthesis(".mod", opts) || ExplicitSynthesis(".wav", opts) || ExplicitSynthesis(".unknown", opts) {
		t.Fatal("unexpected synthesis routing")
	}
}
