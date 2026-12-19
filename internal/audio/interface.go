// Package audio implements local playback and shared audio decoding.
package audio

import "github.com/AuroraStudio-aurorast/neoviolet/internal/playback"

// NewBeepPlayer creates a local player without opening a file or audio device.
func NewBeepPlayer(opts playback.Options) playback.LoadablePlayer {
	p := NewPlayer()
	p.SetSoundfontPath(opts.SoundfontPath)
	p.SetTrackerBackend(opts.TrackerBackend)
	return p
}
