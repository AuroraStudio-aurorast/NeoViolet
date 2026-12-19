package queue

import (
	"maps"
	"slices"
)

// Snapshot copies observable queue state without retaining a live request
// or sharing the random number generator with playback.
func (q Queue) Snapshot() Queue {
	q.Entries = slices.Clone(q.Entries)
	q.Shuffle = q.Shuffle.clone()
	q.Shuffle.Random = nil
	q.ShuffleFailed = maps.Clone(q.ShuffleFailed)
	if q.Removed != nil {
		removed := *q.Removed
		removed.Pending = nil
		q.Removed = &removed
	}
	return q
}

// Clone copies an intent for inspection. Queue edits must use the live
// intent since an undo can refer to the exact request it affected.
func (i *Intent) Clone() *Intent {
	if i == nil {
		return nil
	}
	c := *i
	c.Replacement = slices.Clone(i.Replacement)
	if i.Shuffle != nil {
		state := i.Shuffle.clone()
		state.Random = nil
		c.Shuffle = &state
	}
	return &c
}
