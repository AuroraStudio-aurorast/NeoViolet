package format

import "github.com/AuroraStudio-aurorast/neoviolet/internal/media"

// DetectSource applies the same detection to acquired inputs for all players.
// Header probes leave the decoder cursor untouched.
func DetectSource(input *media.Source) string {
	ext, err := detectHeader(input.ReadAt, true)
	if err == nil {
		return ext
	}
	if input.Remote && !IsSupportedExt(input.Extension) {
		return MIMETypeToExt(input.MIME)
	}
	return input.Extension
}
