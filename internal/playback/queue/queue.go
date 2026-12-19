// Package queue manages session entries and playback navigation without doing
// I/O. The caller owns load generations and passes only the live pending intent.
package queue

import (
	"slices"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
)

// Playback modes control manual navigation and end-of-track decisions.
const (
	Order     = "order"
	RepeatOne = "repeat_one"
	Shuffle   = "shuffle"
)

// Modes lists playback modes in cycling order.
func Modes() []string {
	return []string{Order, RepeatOne, Shuffle}
}

// Entry identifies one occurrence of a track, even when paths are identical.
type Entry struct {
	ID    uint64
	Track library.Track
}

// Queue is ready for use at its zero value. Detached is the playing entry
// removed from Entries, and DetachedNext tracks its successor across edits.
type Queue struct {
	Sequence                        uint64
	Entries                         []Entry
	currentHint                     int
	Current, Detached, DetachedNext uint64
	Removed                         *Removal
	Shuffle                         ShuffleState
	ShuffleFailed                   map[uint64]bool
}

// Removal records one undoable edit and the successor links it changed.
type Removal struct {
	Entry       Entry
	Index       int
	SuccessorOf uint64
	Pending     *Intent
}

// Intent describes a provisional load. Only Accept publishes a replacement
// queue or commits a shuffle choice to the listening history.
type Intent struct {
	Shuffle      *ShuffleState
	DetachedNext uint64
	Detached     bool
	Generation   int
	Entry        uint64
	Track        library.Track
	Replacement  []Entry
	Replace      bool
}

// NewEntry reserves a unique ID without adding the track to the queue.
func (q *Queue) NewEntry(track library.Track) Entry {
	q.Sequence++
	return Entry{ID: q.Sequence, Track: track}
}

// Append declines edits during a pending replacement.
func (q *Queue) Append(track library.Track, pending *Intent) bool {
	if pending != nil && pending.Replace {
		return false
	}
	entry := q.NewEntry(track)
	q.Entries = append(q.Entries, entry)
	if q.Detached != 0 && q.DetachedNext == 0 {
		q.DetachedNext = entry.ID
	}
	if pending != nil && pending.Detached && pending.DetachedNext == 0 {
		pending.DetachedNext = entry.ID
	}
	return true
}

// Select stages a fresh session from the library or a playlist.
func (q *Queue) Select(tracks []library.Track, index int) *Intent {
	if len(tracks) == 0 {
		return nil
	}
	entries := make([]Entry, len(tracks))
	for i, track := range tracks {
		entries[i] = q.NewEntry(track)
	}
	index = max(0, min(index, len(entries)-1))
	return Load(entries[index], entries, true)
}

// Load stages an entry for playback, optionally replacing the queue on success.
func Load(entry Entry, replacement []Entry, replace bool) *Intent {
	return &Intent{Entry: entry.ID, Track: entry.Track, Replacement: replacement, Replace: replace}
}

// CurrentIndex reuses the last position, checking the ID after queue edits.
func (q *Queue) CurrentIndex() int {
	if q.Current == 0 {
		return -1
	}
	i := q.currentHint
	if i < 0 || i >= len(q.Entries) || q.Entries[i].ID != q.Current {
		q.currentHint = Index(q.Entries, q.Current)
	}
	return q.currentHint
}

// Index returns the position of an entry ID or -1 if absent.
func Index(entries []Entry, id uint64) int {
	for i, entry := range entries {
		if entry.ID == id {
			return i
		}
	}
	return -1
}

// Advance chooses what to do at a clean playback boundary. Repeat-one can
// rewind only a live entry. Detached playback continues at its successor.
func (q *Queue) Advance(mode string) (load *Intent, rewind, exhausted bool) {
	if mode == RepeatOne && q.CurrentIndex() >= 0 {
		return nil, true, false
	}
	load, exhausted = q.Step(1, mode, nil)
	return load, false, exhausted
}

// Step handles manual navigation, including repeated requests before a load
// completes. Exhausted reports that all other shuffle candidates failed.
func (q *Queue) Step(delta int, mode string, pending *Intent) (load *Intent, exhausted bool) {
	if delta != -1 && delta != 1 {
		return nil, false
	}
	if mode == Shuffle {
		return q.stepShuffle(delta, pending)
	}
	entries, current, next := q.Entries, q.Current, q.DetachedNext
	replace := pending != nil && pending.Replace
	if pending != nil {
		current, next = pending.Entry, pending.DetachedNext
		if replace {
			entries = pending.Replacement
		}
	}
	index := Index(entries, current)
	if index < 0 {
		if delta > 0 && next != 0 {
			if i := Index(entries, next); i >= 0 {
				return Load(entries[i], nil, false), false
			}
		}
		return nil, false
	}
	index += delta
	if index < 0 || index >= len(entries) {
		return nil, false
	}
	return Load(entries[index], entries, replace), false
}

// Accept commits the loaded entry, preserving library tags where playback
// has no title or artist. A direct load starts a single-track session.
func (q *Queue) Accept(intent *Intent, track library.Track, mode string) {
	q.Detached, q.DetachedNext = 0, 0
	if intent == nil || intent.Track.Path != track.Path {
		entry := q.NewEntry(track)
		q.Entries = []Entry{entry}
		q.Current = entry.ID
		q.Removed = nil
		intent = nil
	} else {
		if intent.Replace {
			q.Entries = slices.Clone(intent.Replacement)
			q.Removed = nil
		}
		q.Current = intent.Entry
		if index := q.CurrentIndex(); index >= 0 {
			current := &q.Entries[index].Track
			current.Duration, current.Album = track.Duration, track.Album
			if track.Title != "" {
				current.Title = track.Title
			}
			if track.Artist != "Unknown Artist" {
				current.Artist = track.Artist
			}
		} else {
			q.Current = 0
			q.Detached, q.DetachedNext = intent.Entry, intent.DetachedNext
			if removed := q.Removed; removed != nil && removed.Pending == intent {
				removed.SuccessorOf = intent.Entry
				removed.Pending = nil
			}
		}
	}
	q.acceptShuffle(intent, mode)
}

// Fail defers a failed shuffle choice and clears playback for immediate switching.
func (q *Queue) Fail(intent *Intent, immediate bool) {
	if intent != nil && intent.Shuffle != nil && !intent.Replace {
		if q.ShuffleFailed == nil {
			q.ShuffleFailed = make(map[uint64]bool)
		}
		q.ShuffleFailed[intent.Entry] = true
	}
	if immediate {
		q.Current, q.Detached, q.DetachedNext = 0, 0, 0
	}
}

// Remove returns the new cursor index, or -1 for an empty queue.
func (q *Queue) Remove(index int, pending *Intent) int {
	if len(q.Entries) == 0 {
		return -1
	}
	index = max(0, min(index, len(q.Entries)-1))
	entry := q.Entries[index]
	q.Removed = &Removal{Entry: entry, Index: index}
	next := uint64(0)
	if index+1 < len(q.Entries) {
		next = q.Entries[index+1].ID
	}
	if q.Current == entry.ID {
		q.Current = 0
		q.Detached = entry.ID
		q.DetachedNext = next
	}
	if q.DetachedNext == entry.ID {
		q.Removed.SuccessorOf = q.Detached
		q.DetachedNext = next
	}
	if pending != nil && !pending.Replace {
		if pending.Entry == entry.ID {
			pending.Detached = true
			pending.DetachedNext = next
		} else if pending.DetachedNext == entry.ID {
			q.Removed.Pending = pending
			pending.DetachedNext = next
		}
	}
	q.Entries = slices.Delete(q.Entries, index, index+1)
	return max(0, min(index, len(q.Entries)-1))
}

// Undo restores the last removal and returns its index, or -1 for a no-op.
func (q *Queue) Undo(pending *Intent) int {
	removed := q.Removed
	if removed == nil {
		return -1
	}
	index := min(removed.Index, len(q.Entries))
	q.Entries = slices.Insert(q.Entries, index, removed.Entry)
	if q.Detached == removed.Entry.ID {
		q.Current = q.Detached
		q.Detached, q.DetachedNext = 0, 0
	} else if q.Detached != 0 && q.Detached == removed.SuccessorOf {
		q.DetachedNext = removed.Entry.ID
	}
	if pending != nil {
		if pending.Entry == removed.Entry.ID {
			pending.Detached, pending.DetachedNext = false, 0
		} else if pending == removed.Pending {
			pending.DetachedNext = removed.Entry.ID
		}
	}
	q.Removed = nil
	return index
}

// Move swaps two entries and returns the destination index, or -1 for a no-op.
func (q *Queue) Move(index, delta int) int {
	j := index + delta
	if index < 0 || index >= len(q.Entries) || j < 0 || j >= len(q.Entries) || j == index {
		return -1
	}
	q.Entries[index], q.Entries[j] = q.Entries[j], q.Entries[index]
	return j
}
