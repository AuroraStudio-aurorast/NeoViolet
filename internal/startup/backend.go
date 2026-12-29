package startup

import (
	"fmt"
	"os"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/mpd"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

// BackendFactory fixes the output for this process, including first-run setup.
// Connecting to MPD is deferred until the first media load.
func BackendFactory(name string, target config.MPDConfig) (playback.PlayerFactory, error) {
	switch name {
	case "", config.PlaybackBackendBeep:
		return audio.NewBeepPlayer, nil
	case config.PlaybackBackendMPD:
		if err := target.Validate(); err != nil {
			return nil, err
		}
		return mpd.Factory(target, os.Getenv("NEOVIOLET_MPD_PASSWORD")), nil
	default:
		return nil, fmt.Errorf("unknown playback backend %q (choose beep or mpd)", name)
	}
}
