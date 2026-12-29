package startup

import (
	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

// BackendOverride applies only to this process, including later live switches.
type BackendOverride struct {
	Name    string
	Factory playback.PlayerFactory
	MPVPath string
}

func (o BackendOverride) executable(saved string) string {
	if o.MPVPath != "" {
		return o.MPVPath
	}
	return saved
}

// Resolve selects a backend for an existing session.
func (o BackendOverride) Resolve(name, path string) (playback.PlayerFactory, error) {
	return backend.Factory(name, o.executable(path))
}

// StartupFactory also admits backends that require a dedicated session.
func (o BackendOverride) StartupFactory(name string, target config.Config) (playback.PlayerFactory, error) {
	return backend.Startup(name, backend.Options{MPVPath: o.executable(target.MPVPath), MPD: target.MPD, UPnPDevice: target.UPnPDevice})
}
