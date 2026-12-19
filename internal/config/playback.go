package config

import "slices"

// Track switch modes choose when a replacement request unloads the current song.
const (
	TrackSwitchOnSuccess = "on_success"
	TrackSwitchImmediate = "immediate"
)

// Playback modes choose the next entry after a track finishes.
const (
	PlaybackOrder     = "order"
	PlaybackRepeatOne = "repeat_one"
	PlaybackShuffle   = "shuffle"
)

// PlaybackModes returns the modes in keyboard and settings order.
func PlaybackModes() []string {
	return []string{PlaybackOrder, PlaybackRepeatOne, PlaybackShuffle}
}

// ValidPlaybackMode reports whether mode is a supported configuration value.
func ValidPlaybackMode(mode string) bool {
	return slices.Contains(PlaybackModes(), mode)
}
