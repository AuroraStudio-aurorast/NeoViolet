package lyrics

import "time"

// Source identifies how a lyric document reached the player.
type Source string

// Supported local and remote sources.
const (
	Sidecar  Source = "sidecar"
	Embedded Source = "embedded"
	Online   Source = "online"
)

// Origin records what was parsed separately from how it was acquired.
// Data.Format remains the legacy selector used for next-track preference.
type Origin struct {
	Source   Source
	Format   string
	Provider string
}

// Role is the semantic function of a display part.
type Role string

// Part roles distinguish translations from backing vocals and line breaks.
const (
	Original     Role = "original"
	Translation  Role = "translation"
	Background   Role = "background"
	Continuation Role = "continuation"
)

// PartRole prefers explicit roles (including single-segment TTML lines).
func (d *Data) PartRole(l LyricLine, i int) Role {
	if i >= 0 && i < len(l.Roles) {
		return l.Roles[i]
	}
	if i == 0 {
		return Original
	}
	if d.TranslationsInParts {
		return Translation
	}
	return Continuation
}

// Document exposes the semantic cues independently of the playback view.
// In particular, plain text has no timestamps. Its legacy display projection
// uses a fixed interval so existing players can still advance through it.
type Document struct {
	Origin                                Origin
	Title, Artist, Album, Author, Creator string
	Agents, Properties                    map[string]string
	Cues                                  []Cue
}

// Cue represents one lyric event and its related text segments.
type Cue struct {
	Agent      string
	Timed      bool
	Start, End time.Duration
	Parts      []Part
}

// Part associates a single text segment with its role and optional timings.
type Part struct {
	Role  Role
	Text  string
	Words []WordFragment
}

// Document is a read-only adapter over parsed data. Word slices and metadata
// are shared with the parsed file.
func (d *Data) Document() Document {
	doc := Document{Origin: d.Origin, Title: d.Title, Artist: d.Artist, Album: d.Album, Author: d.Author, Creator: d.Creator, Agents: d.Agents, Properties: d.Properties, Cues: make([]Cue, len(d.Lines))}
	for i, l := range d.Lines {
		cue := Cue{Agent: l.Agent, Timed: !d.Untimed, Parts: make([]Part, l.PartCount())}
		if cue.Timed {
			cue.Start, cue.End = l.Time, l.End
		}
		for j := range cue.Parts {
			cue.Parts[j] = Part{Role: d.PartRole(l, j), Text: l.Part(j)}
			if j == 0 && cue.Timed {
				cue.Parts[j].Words = l.Words
			}
		}
		doc.Cues[i] = cue
	}
	return doc
}
