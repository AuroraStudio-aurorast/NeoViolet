// Package backend wires installed playback implementations into the application.
package backend

import (
	"fmt"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/mpv"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

// Factory resolves an explicit choice without starting a player or an audio device.
func Factory(name, executable string) (playback.PlayerFactory, error) {
	switch name {
	case "beep":
		return audio.NewBeepPlayer, nil
	case "mpv":
		return mpv.Factory(executable)
	default:
		return nil, fmt.Errorf("unknown playback backend %q (expected beep or mpv)", name)
	}
}
