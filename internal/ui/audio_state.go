package ui

import (
	"fmt"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/logger"
)

// TogglePlayback switches between playing and paused.
func (a *AudioState) TogglePlayback() {
	if a.Player == nil {
		return
	}
	if err := a.SetPlaying(!a.Player.IsPlaying()); err != nil {
		logger.Warn("Playback failed", "err", err)
	}
}

// resetTrackDisplay discards presentation state belonging to the previous track.
func (a *AudioState) resetTrackDisplay() {
	a.CurrentSong = ""
	a.Artist = ""
	a.Album = ""
	a.Lyrics = nil
	a.AgentFilter = ""
	a.timeline = nil
	a.LyricIndex = -1
	a.LyricScrollOffset = 0
	a.LyricScrollTick = 0
	a.LastLyricIndex = 0
	a.ActiveLyricLines = nil
	a.lastActiveSig = ""
	a.LyricNextIndex = -1
	a.LyricGapDuration = 0
}

// SeekRelative seeks forward or backward by the given delta.
func (a *AudioState) SeekRelative(delta time.Duration) time.Duration {
	position, err := a.SeekBy(delta)
	if err != nil {
		logger.Warn("Seek failed", "err", err)
	}
	return position
}

// UpdateLyricIndex computes the active lyric line for the current position.
func (a *AudioState) UpdateLyricIndex() {
	// Reset gap tracking state; set below if in a gap
	a.LyricNextIndex = -1
	a.LyricGapDuration = 0

	if a.Lyrics == nil {
		a.LyricIndex = -1
		a.ActiveLyricLines = nil
		a.LyricScrollOffset = 0
		return
	}

	pos := a.lyricTimeline().At(a.Elapsed)
	active := pos.Active
	a.ActiveLyricLines = active

	// Compute signature for change detection
	sig := ""
	for _, l := range active {
		sig += fmt.Sprintf("%d|%s|", l.Time.Nanoseconds(), l.Text)
	}
	if sig != a.lastActiveSig {
		a.lastActiveSig = sig
		a.LyricScrollOffset = 0
		a.LyricScrollTick = 0
	}

	if pos.Index >= 0 && pos.Index != a.LastLyricIndex {
		a.LastLyricIndex = pos.Index
		a.LyricScrollOffset = 0
		a.LyricScrollTick = 0
	}
	a.LyricIndex = pos.Index
	a.LyricNextIndex = pos.Next
	a.LyricGapDuration = pos.Gap
}

// HasPlayer reports whether the current track has an active transport.
func (a *AudioState) HasPlayer() bool { return a.Player != nil }

// CurrentPath is safe to use for presentation and local sidecar discovery.
func (a *AudioState) CurrentPath() string {
	if a.Player == nil {
		return ""
	}
	return a.Player.Path()
}

// AdvanceLyricScroll advances the marquee scroll offset for long lyric lines.
func (a *AudioState) AdvanceLyricScroll(scrollSpeed int, maxWidth int) {
	if a.Lyrics == nil || a.LyricIndex < 0 {
		return
	}
	text := a.Lyrics.Lines[a.LyricIndex].Text
	displayWidth := lipgloss.Width(text)
	if displayWidth <= maxWidth {
		return
	}
	a.LyricScrollTick++
	if a.LyricScrollTick < scrollSpeed {
		return
	}
	a.LyricScrollTick = 0
	a.LyricScrollOffset++
	if a.LyricScrollOffset > displayWidth-maxWidth+10 {
		a.LyricScrollOffset = 0
	}
}
