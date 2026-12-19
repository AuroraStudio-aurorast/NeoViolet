package ui

import (
	"fmt"
	"sort"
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

	active := a.Lyrics.ActiveLines(a.Elapsed)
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

	// If exactly one active line, find its index for marquee-scroll support.
	// Multiple active lines (overlapping) disable marquee scroll.
	if len(active) == 1 {
		for i, line := range a.Lyrics.Lines {
			if line.Time == active[0].Time && line.Text == active[0].Text {
				if i != a.LastLyricIndex {
					a.LastLyricIndex = i
					a.LyricScrollOffset = 0
					a.LyricScrollTick = 0
				}
				a.LyricIndex = i
				return
			}
		}
	}
	a.LyricIndex = -1

	// Gap detection: no active lines -> find the next upcoming lyric line
	if len(active) == 0 && len(a.Lyrics.Lines) > 0 {
		filterAgent := a.Lyrics.AgentFilter
		nextIdx := sort.Search(len(a.Lyrics.Lines), func(i int) bool {
			return a.Lyrics.Lines[i].Time > a.Elapsed
		})
		// Advance past the gap to the first line matching the agent filter
		for filterAgent != "" && nextIdx < len(a.Lyrics.Lines) && a.Lyrics.Lines[nextIdx].Agent != filterAgent {
			nextIdx++
		}
		a.LyricNextIndex = nextIdx

		// Total gap duration: from previous line's end (or Time if End==0) to
		// next line's Time. For song start (nextIdx==0), gap starts at 0.
		// Used by the view to decide dots (>5s) vs placeholder (<=5s).
		if nextIdx < len(a.Lyrics.Lines) {
			gapStart := time.Duration(0)
			if nextIdx > 0 {
				prev := a.Lyrics.Lines[nextIdx-1]
				gapStart = prev.End
				if gapStart <= 0 {
					gapStart = prev.Time
				}
			}
			a.LyricGapDuration = a.Lyrics.Lines[nextIdx].Time - gapStart
		}
	}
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
