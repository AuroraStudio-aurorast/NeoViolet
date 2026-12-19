// Package app translates external controls and playback snapshots without
// holding a player, GUI connection or operating-system controller.
package app

import (
	"errors"
	"math"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/ipc"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

// IPCCommand reports whether a GUI request is a playback command. Validation
// errors are handled requests so the caller can return the original wire error.
func IPCCommand(m ipc.Message, s playback.Snapshot) (playback.Command, bool, error) {
	var cmd playback.Command
	// During a rewind the session still owns a track, but the worker holds the
	// player. Only unqualified transport requests can change its pending state.
	available := s.HasTrack && !s.Rewinding
	guarded := m.Type == "seek_relative" || (m.Type == "play_pause" && m.TrackID != nil)
	if guarded && (m.TrackID == nil || *m.TrackID != s.TrackID || s.Loading || !available) {
		return cmd, true, errors.New("requested track is no longer available")
	}
	const limit = float64(math.MaxInt64) / float64(time.Second)
	switch m.Type {
	case "set_volume":
		if m.Volume == nil || math.IsNaN(*m.Volume) || *m.Volume < 0 || *m.Volume > 1 {
			return cmd, true, errors.New("volume must be between 0 and 1")
		}
		cmd.Kind, cmd.Volume = playback.SetVolume, *m.Volume
	case "seek":
		if m.Position == nil || math.IsNaN(*m.Position) || *m.Position < 0 || *m.Position >= limit {
			return cmd, true, errors.New("position must be a nonnegative number of seconds")
		}
		if !available {
			return cmd, true, errors.New("no audio loaded")
		}
		cmd.Kind, cmd.Position = playback.Seek, time.Duration(*m.Position*float64(time.Second))
		if s.Duration > 0 {
			cmd.Position = min(cmd.Position, s.Duration)
		}
	case "seek_relative":
		if m.Delta == nil || math.IsNaN(*m.Delta) || math.Abs(*m.Delta) >= limit {
			return cmd, true, errors.New("delta must be a valid number of seconds")
		}
		cmd.Kind, cmd.Position = playback.SeekRelative, time.Duration(*m.Delta*float64(time.Second))
	case "play", "pause", "play_pause":
		if !s.HasTrack && !s.Rewinding {
			return cmd, true, errors.New("no audio loaded")
		}
		switch m.Type {
		case "play":
			cmd.Kind = playback.Play
		case "pause":
			cmd.Kind = playback.Pause
		case "play_pause":
			cmd.Kind = playback.Toggle
		}
	default:
		return cmd, false, nil
	}
	if guarded {
		cmd.ExpectedTrack = new(s.TrackID)
	}
	return cmd, true, nil
}

// GUIState projects seconds and display-safe identifiers. The sender owns
// revision numbers and publishes a new one only when sending a frame.
func GUIState(s playback.Snapshot, desktopLyrics bool, configDir string) ipc.PlaybackState {
	return ipc.PlaybackState{
		TrackID: s.TrackID, Path: audiourl.Redact(s.Path),
		Title: s.Title, Artist: s.Artist, Album: s.Album,
		HasTrack: s.HasTrack, Playing: s.IsPlaying, Loading: s.Loading,
		DesktopLyrics: desktopLyrics, ConfigDir: configDir,
		Duration: s.Duration.Seconds(), Position: s.Elapsed.Seconds(), Volume: s.Volume,
	}
}
