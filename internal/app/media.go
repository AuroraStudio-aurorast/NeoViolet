package app

import (
	"math"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/mediactl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback/queue"
)

// MediaCommand converts OS media controls to playback commands. Reject
// unrepresentable microseconds before multiplication can reverse a seek.
func MediaCommand(m mediactl.Command) (playback.Command, bool) {
	var cmd playback.Command
	switch m.Type {
	case mediactl.CmdNext:
		cmd.Kind = playback.Next
	case mediactl.CmdPrev:
		cmd.Kind = playback.Previous
	case mediactl.CmdPlayPause:
		cmd.Kind = playback.Toggle
	case mediactl.CmdPlay:
		cmd.Kind = playback.Play
	case mediactl.CmdPause:
		cmd.Kind = playback.Pause
	case mediactl.CmdStop:
		cmd.Kind = playback.Stop
	case mediactl.CmdSeek, mediactl.CmdSetPosition:
		if m.Value > math.MaxInt64/int64(time.Microsecond) || m.Value < math.MinInt64/int64(time.Microsecond) {
			return cmd, false
		}
		cmd.Kind = playback.Seek
		if m.Type == mediactl.CmdSeek {
			cmd.Kind = playback.SeekRelative
		}
		cmd.Position = time.Duration(m.Value) * time.Microsecond
	case mediactl.CmdSetVolume:
		if math.IsNaN(m.Volume) || math.IsInf(m.Volume, 0) {
			return cmd, false
		}
		cmd.Kind, cmd.Volume = playback.SetVolume, m.Volume
	default:
		return cmd, false
	}
	return cmd, true
}

// MediaState keeps native durations and shares the read-only cover image.
func MediaState(s playback.Snapshot) mediactl.PlayState {
	return mediactl.PlayState{
		Title: s.Title, Artist: s.Artist, Album: s.Album,
		Duration: s.Duration, Position: s.Elapsed, Playing: s.IsPlaying,
		RepeatOne: s.Mode == queue.RepeatOne, Shuffle: s.Mode == queue.Shuffle,
		Volume: s.Volume, HasTrack: s.HasTrack, Cover: s.Cover,
	}
}
