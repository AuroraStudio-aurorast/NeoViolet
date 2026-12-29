// Package backend binds the read-only catalog to concrete player factories.
package backend

import (
	"fmt"
	"os"
	"strings"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/catalog"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/mpd"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/mpv"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/upnp"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

// Options is a snapshot of the effective settings for a factory resolution.
type Options struct {
	MPVPath    string
	MPD        config.MPDConfig
	UPnPDevice string
}

var providers = map[string]func(Options) (playback.PlayerFactory, error){
	catalog.Beep: func(Options) (playback.PlayerFactory, error) { return audio.NewBeepPlayer, nil },
	catalog.MPV:  func(o Options) (playback.PlayerFactory, error) { return mpv.Factory(o.MPVPath) },
	catalog.UPnP: func(o Options) (playback.PlayerFactory, error) {
		if _, err := config.RendererURL(o.UPnPDevice); err != nil {
			return nil, err
		}
		return upnp.Factory(o.UPnPDevice), nil
	},
	catalog.MPD: func(o Options) (playback.PlayerFactory, error) {
		if err := o.MPD.Validate(); err != nil {
			return nil, err
		}
		return mpd.Factory(o.MPD, os.Getenv("NEOVIOLET_MPD_PASSWORD")), nil
	},
}

// Startup resolves any registered backend without opening a device or connection.
func Startup(name string, opts Options) (playback.PlayerFactory, error) {
	provider := providers[name]
	if _, ok := catalog.Lookup(name); !ok || provider == nil {
		return nil, fmt.Errorf("unknown playback backend %q (expected %s)", name, strings.Join(catalog.IDs(), ", "))
	}
	return provider(opts)
}

// Factory resolves a runtime selection. A session-bound player must never
// be substituted for a paused, seekable candidate during a live switch.
func Factory(name, executable string) (playback.PlayerFactory, error) {
	if d, ok := catalog.Lookup(name); ok && !d.LiveSwitch {
		return nil, fmt.Errorf("%s requires a restart; select it in settings or with --backend", d.DisplayName)
	}
	return Startup(name, Options{MPVPath: executable})
}
