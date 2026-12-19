package queue

import (
	"math/rand/v2"
	"slices"
)

// ShuffleHistoryLimit bounds the number of accepted choices kept for navigation.
const ShuffleHistoryLimit = 1024

// ShuffleState tracks a round and its listening history. Pending loads own a clone. Only a successful load publishes its navigation
// state, so failed and superseded requests never enter the listening history.
type ShuffleState struct {
	Bag, Played, History, Pending []uint64
	Cursor                        int
	Heard                         uint64
	Initialized                   bool
	HistoryTarget                 bool
	Random                        *rand.Rand
}

func (s ShuffleState) clone() ShuffleState {
	s.Bag = slices.Clone(s.Bag)
	s.Played = slices.Clone(s.Played)
	s.History = slices.Clone(s.History)
	s.Pending = slices.Clone(s.Pending)
	return s
}

func (s *ShuffleState) init(current uint64) {
	if s.Random == nil {
		// #nosec G404 -- playback order is not security-sensitive.
		s.Random = rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64()))
	}
	if !s.Initialized {
		s.Initialized = true
		s.Heard = current
		s.Cursor = -1
		if current != 0 {
			s.Played = append(s.Played, current)
			s.History = append(s.History, current)
			s.Cursor = 0
		}
	}
}

func (s *ShuffleState) sync(entries []Entry, current uint64) {
	s.init(current)
	live := make(map[uint64]bool, len(entries))
	for _, entry := range entries {
		live[entry.ID] = true
	}
	s.Bag = slices.DeleteFunc(s.Bag, func(id uint64) bool { return !live[id] })
	known := make(map[uint64]bool, len(entries))
	for _, ids := range [][]uint64{s.Bag, s.Played, s.Pending} {
		for _, id := range ids {
			known[id] = true
		}
	}
	previous := len(s.Bag)
	for _, entry := range entries {
		if !known[entry.ID] {
			s.Bag = append(s.Bag, entry.ID)
		}
	}
	if previous == len(s.Bag) {
		return
	}
	// Shuffle new entries, then interleave them in one pass without changing
	// the relative order of the existing bag.
	s.Random.Shuffle(len(s.Bag)-previous, func(i, j int) {
		i, j = i+previous, j+previous
		s.Bag[i], s.Bag[j] = s.Bag[j], s.Bag[i]
	})
	if previous == 0 {
		return
	}
	additions := slices.Clone(s.Bag[previous:])
	for old, added := previous, len(additions); added > 0; {
		if old > 0 && s.Random.IntN(old+added) < old {
			old--
			s.Bag[old+added] = s.Bag[old]
		} else {
			added--
			s.Bag[old+added] = additions[added]
		}
	}
}

func (s *ShuffleState) next(entries []Entry, current uint64, delta int) uint64 {
	s.sync(entries, current)
	for i := s.Cursor + delta; i >= 0 && i < len(s.History); i += delta {
		if Index(entries, s.History[i]) >= 0 {
			s.Cursor = i
			s.HistoryTarget = true
			return s.History[i]
		}
	}
	if delta < 0 || len(entries) == 0 {
		return 0
	}
	s.HistoryTarget = false
	if len(s.Bag) == 0 {
		// Exhausting provisional selections does not complete the listening
		// round. Cycle the reserved choices until one actually loads.
		for _, id := range s.Pending {
			if Index(entries, id) >= 0 && !slices.Contains(s.Played, id) && !slices.Contains(s.Bag, id) {
				s.Bag = append(s.Bag, id)
			}
		}
	}
	if len(s.Bag) == 0 {
		s.refill(entries)
	}
	// The first accepted choice of a new round must differ from the last
	// heard track, even when many provisional requests precede acceptance.
	index := slices.IndexFunc(s.Bag, func(id uint64) bool { return len(entries) == 1 || id != s.Heard })
	if index < 0 {
		for _, id := range s.Pending {
			if id != s.Heard && Index(entries, id) >= 0 && !slices.Contains(s.Played, id) {
				return id
			}
		}
		// A history visit can leave only the just-heard entry in the bag.
		// There is no distinct choice left in this round; begin another one.
		s.refill(entries)
		index = slices.IndexFunc(s.Bag, func(id uint64) bool { return id != s.Heard })
	}
	id := s.Bag[index]
	s.Bag = slices.Delete(s.Bag, index, index+1)
	if !slices.Contains(s.Pending, id) {
		s.Pending = append(s.Pending, id)
	}
	return id
}

func (s *ShuffleState) refill(entries []Entry) {
	s.Played, s.Pending = nil, nil
	s.Bag = s.Bag[:0]
	for _, entry := range entries {
		s.Bag = append(s.Bag, entry.ID)
	}
	s.Random.Shuffle(len(s.Bag), func(i, j int) { s.Bag[i], s.Bag[j] = s.Bag[j], s.Bag[i] })
}

func (s *ShuffleState) accept(entries []Entry, id uint64) {
	s.sync(entries, id)
	fromHistory := s.HistoryTarget
	// Superseded targets remain eligible in this round: they were never heard.
	for _, skipped := range s.Pending {
		if (skipped != id || fromHistory) && Index(entries, skipped) >= 0 && !slices.Contains(s.Played, skipped) && !slices.Contains(s.Bag, skipped) {
			s.Bag = append(s.Bag, skipped)
		}
	}
	s.Pending = nil
	s.Heard = id
	if fromHistory {
		return
	}
	s.Bag = slices.DeleteFunc(s.Bag, func(entry uint64) bool { return entry == id })
	if !slices.Contains(s.Played, id) {
		s.Played = append(s.Played, id)
	}
	if s.Cursor >= 0 && s.History[s.Cursor] == id {
		return
	}
	s.History = append(s.History[:s.Cursor+1], id)
	if len(s.History) > ShuffleHistoryLimit {
		s.History = slices.Clone(s.History[len(s.History)-ShuffleHistoryLimit:])
	}
	s.Cursor = len(s.History) - 1
}

func (q *Queue) stepShuffle(delta int, intent *Intent) (*Intent, bool) {
	entries, current, replace := q.Entries, q.Current, false
	if current == 0 {
		current = q.Detached
	}

	if current == 0 && intent == nil {
		// Immediate switching may unload a track before a candidate fails.
		// Its last heard entry is still the shuffle navigation anchor.
		current = q.Shuffle.Heard
		if current == 0 {
			return nil, false
		}
	}
	state := q.Shuffle.clone()
	state.init(current)
	pendingNew := false
	if intent != nil {
		current = intent.Entry
		if intent.Replace {
			entries, replace = intent.Replacement, true
			state = ShuffleState{Random: state.Random}
			state.init(0)
		}
		if intent.Shuffle != nil {
			state = intent.Shuffle.clone()
			pendingNew = !state.HistoryTarget
		} else {
			state.sync(entries, 0)
			state.Bag = slices.DeleteFunc(state.Bag, func(id uint64) bool { return id == current })
			if !slices.Contains(state.Played, current) {
				state.Pending = append(state.Pending, current)
			}
			pendingNew = true
		}
	}
	if delta > 0 && !replace && len(q.ShuffleFailed) > 0 {
		available := make([]Entry, 0, len(entries))
		for _, entry := range entries {
			if !q.ShuffleFailed[entry.ID] {
				available = append(available, entry)
			}
		}
		if len(available) == 0 || (len(available) == 1 && available[0].ID == state.Heard) {
			q.ShuffleFailed = nil
			return nil, true
		}
		entries = available
	}
	var id uint64
	if delta < 0 && pendingNew && state.Cursor >= 0 {
		// The loading target was never heard. Previous first returns to the
		// accepted history cursor instead of stepping past it.
		id = state.History[state.Cursor]
		state.HistoryTarget = true
		if Index(entries, id) < 0 {
			id = state.next(entries, current, delta)
		}
	} else {
		id = state.next(entries, current, delta)
	}
	index := Index(entries, id)
	if index < 0 {
		return nil, false
	}
	load := Load(entries[index], entries, replace)
	load.Shuffle = &state
	return load, false
}

func (q *Queue) acceptShuffle(intent *Intent, mode string) {
	// A successful load ends the failure streak. Skipped entries can be
	// retried on a later step without having been added to the history.
	q.ShuffleFailed = nil
	if mode != Shuffle {
		q.Shuffle = ShuffleState{}
		return
	}
	switch {
	case intent != nil && intent.Shuffle != nil:
		q.Shuffle = *intent.Shuffle
	case intent == nil || intent.Replace:
		// Keep the random source independent of session history so that
		// seeded playback stays reproducible across replacements.
		q.Shuffle = ShuffleState{Random: q.Shuffle.Random}
	default:
		q.Shuffle.HistoryTarget = false
	}
	id := q.Current
	if id == 0 {
		id = q.Detached
	}
	q.Shuffle.accept(q.Entries, id)
}

// ResetShuffle anchors navigation at the last accepted track after a mode change.
func (q *Queue) ResetShuffle(pending *Intent) {
	q.Shuffle = ShuffleState{}
	q.ShuffleFailed = nil
	current := q.Current
	if current == 0 {
		current = q.Detached
	}
	q.Shuffle.init(current)
	if pending != nil {
		pending.Shuffle = nil
	}
}
