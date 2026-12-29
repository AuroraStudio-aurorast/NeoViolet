package startup

import (
	"os"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/mpd"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

// StartupFactory binds MPD to a dedicated partition for the entire session.
// Only local players support preparing a seekable live replacement.
func (o BackendOverride) StartupFactory(name, path string, target config.MPDConfig) (playback.PlayerFactory, error) {
	if name != config.PlaybackBackendMPD {
		return o.Resolve(name, path)
	}
	if err := target.Validate(); err != nil {
		return nil, err
	}
	return mpd.Factory(target, os.Getenv("NEOVIOLET_MPD_PASSWORD")), nil
}
