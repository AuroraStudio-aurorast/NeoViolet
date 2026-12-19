package config

import (
	"slices"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback/queue"
)

// Track switch modes choose when a replacement request unloads the current song.
const (
	TrackSwitchOnSuccess = "on_success"
	TrackSwitchImmediate = "immediate"
)

// Playback modes choose the next entry after a track finishes.
const (
	PlaybackOrder     = queue.Order
	PlaybackRepeatOne = queue.RepeatOne
	PlaybackShuffle   = queue.Shuffle
)

// PlaybackModes returns the modes in keyboard and settings order.
func PlaybackModes() []string {
	return queue.Modes()
}

// ValidPlaybackMode reports whether mode is a supported configuration value.
func ValidPlaybackMode(mode string) bool {
	return slices.Contains(PlaybackModes(), mode)
}
