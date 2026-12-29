package render

import (
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/format"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/pcm"
)

// ExplicitSynthesis reports whether a native player would bypass a configured
// SoundFont or tracker engine. A transport can require additional conversion.
func ExplicitSynthesis(ext string, opts pcm.Options) bool {
	if ext == ".mid" || ext == ".midi" {
		return opts.SoundfontPath != ""
	}
	return opts.TrackerBackend != "" && opts.TrackerBackend != "auto" && format.IsSyntheticFormat(ext)
}
