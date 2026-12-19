package format

import (
	"strings"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/synth"
)

// Recognize known module extensions even when the optional engine is missing.
var syntheticFormats = map[string]bool{
	".mid":  true,
	".midi": true,
	".mod":  true,
	".xm":   true,
	".s3m":  true,
	".it":   true,
	".mptm": true,
	".stm":  true,
	".nst":  true,
	".wow":  true,
	".ult":  true,
	".669":  true,
	".mtm":  true,
	".mdl":  true,
	".far":  true,
	".ptm":  true,
	".okt":  true,
	".dmf":  true,
	".dbm":  true,
	".digi": true,
	".imf":  true,
	".j2b":  true,
	".mo3":  true,
	".umx":  true,
	".gdm":  true,
}

// IsSyntheticFormat reports whether an extension describes MIDI or a tracker
// module. Recognition does not guarantee the required engine is available.
func IsSyntheticFormat(ext string) bool {
	ext = strings.ToLower(ext)
	if syntheticFormats[ext] {
		return true
	}
	for _, se := range synth.OpenmptSupportedFormats() {
		if "."+se == ext {
			return true
		}
	}
	return false
}

// RequiresOpenMPT identifies known tracker extensions outside the built-in
// engine's set. Unknown extensions are left to content detection.
func RequiresOpenMPT(ext string) bool {
	ext = strings.ToLower(ext)
	return syntheticFormats[ext] && ext != ".mid" && ext != ".midi" && !synth.GotrackerSupportsExtension(ext)
}

// IsCandidate accepts discoverable audio extensions, including synthetic
// formats that may require an optional engine. Only decoding confirms support.
func IsCandidate(ext string) bool {
	ext = strings.ToLower(ext)
	return IsSupportedExt(ext) || IsSyntheticFormat(ext)
}
