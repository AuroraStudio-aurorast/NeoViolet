package lyrics

import (
	"fmt"
	"strings"
	"time"
)

// WordFragment is a single timed word within a lyric line.
type WordFragment struct {
	Time time.Duration
	// End is the moment the word stops being sung. Zero means unknown: the
	// source format carried no duration for it, so WordEnd falls back to the next
	// fragment's Time and then to the line's End.
	End  time.Duration
	Text string
}

// LyricLine is a single timed lyric line, optionally with word fragments.
type LyricLine struct {
	Time  time.Duration
	End   time.Duration // 0 means unbounded (legacy format behavior)
	Text  string
	Words []WordFragment
	Agent string // agent ID (e.g. "v1", "v2") or "" for no agent

	// Parts holds the display sub-lines of an event that carries more than one
	// line of text: LRC merges same-timestamp entries and a SRT cue can have
	// several lines. nil means "plain line, Text is the only display source",
	// which keeps every parser and renderer that ignores sub-lines untouched.
	// Invariant: Parts != nil implies len(Parts) >= 2.
	Parts []string
	Roles []Role
}

// PartCount returns how many display rows this line has; always at least 1.
func (l LyricLine) PartCount() int {
	if len(l.Parts) == 0 {
		return 1
	}
	return len(l.Parts)
}

// WordEnd returns the moment word i of the line stops being sung. It resolves
// the most specific source available: the fragment's own End, then the next
// fragment's Time, then the line's End. It returns 0 when none of them bound the
// word, which callers must read as "unbounded" rather than "instant".
func (l LyricLine) WordEnd(i int) time.Duration {
	if i < 0 || i >= len(l.Words) {
		return 0
	}
	w := l.Words[i]
	if w.End > w.Time {
		return w.End
	}
	if i+1 < len(l.Words) {
		return l.Words[i+1].Time
	}
	if l.End > w.Time {
		return l.End
	}
	return 0
}

// Part returns the i-th display sub-line. i must be in [0, PartCount()); for a
// line without Parts every i returns Text, so callers can loop uniformly.
func (l LyricLine) Part(i int) string {
	if len(l.Parts) == 0 {
		return l.Text
	}
	return l.Parts[i]
}

// Data is the parsed lyric result returned by parsers.
type Data struct {
	Origin  Origin
	Untimed bool
	Title   string
	Artist  string
	Album   string
	Author  string
	Creator string
	Offset  int
	Lines   []LyricLine
	Path    string
	Format  string // parser name that produced this data ("lrc", "ttml", etc.)

	// TranslationsInParts declares that the display parts after the first are
	// translations of the first, so that a bilingual event can be told apart from
	// one whose author broke a sentence across lines. Only LRC (a same-timestamp
	// merge) and TTML (ordered [original, background vocal, translation]) set it;
	// SRT, SMI and embedded SYLT parts are line breaks and leave it false.
	TranslationsInParts bool

	// Agents maps agent ID to display name (e.g. "v1" -> "Taylor Swift").
	// Populated by the TTML parser from <ttm:agent> + <amll:meta key="artists">,
	// and by the SMI parser from <P Class=...>.
	Agents map[string]string

	// Properties stores extended metadata (e.g. "ncmMusicId", "musicName").
	// Populated by TTML parser from <amll:meta> elements.
	Properties map[string]string
}

// ActiveLines is for one-off lookups. Playback retains a Timeline.
func (d *Data) ActiveLines(elapsed time.Duration) []LyricLine {
	return NewTimeline(d, "").At(elapsed).Active
}

// LineDisplayText returns the display text for a lyric line,
// including the agent prefix if applicable.
func (d *Data) LineDisplayText(line LyricLine) string {
	if line.Agent == "" {
		return line.Text
	}
	name := ""
	if d.Agents != nil {
		name = d.Agents[line.Agent]
	}
	if name == "" {
		name = strings.ToUpper(line.Agent)
	}
	return fmt.Sprintf("%s: %s", name, line.Text)
}

// VisibleLine couples a lyric line with its index in Data.Lines, so callers can
// map back to the original slice (the panel uses the index for karaoke and for
// locating the current group).
type VisibleLine struct {
	Index int
	Line  LyricLine
}

// VisibleLines returns the unfiltered display sequence.
func (d *Data) VisibleLines() []VisibleLine { return NewTimeline(d, "").VisibleLines() }
