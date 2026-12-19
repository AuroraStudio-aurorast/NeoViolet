package queue

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
)

var tracks = []library.Track{
	{Path: "a", Title: "first", Artist: "artist"},
	{Path: "a", Title: "duplicate"},
	{Path: "c"},
}

func loaded(mode string) *Queue {
	q := new(Queue)
	i := q.Select(tracks, 0)
	q.Accept(i, i.Track, mode)
	return q
}

func step(t *testing.T, q *Queue, delta int, mode string, pending *Intent) *Intent {
	t.Helper()
	i, exhausted := q.Step(delta, mode, pending)
	if i == nil || exhausted {
		t.Fatalf("step %d in %s failed (exhausted=%v)", delta, mode, exhausted)
	}
	return i
}

func TestPendingReplacement(t *testing.T) {
	q := loaded(Order)
	before := slices.Clone(q.Entries)
	i := q.Select(tracks, -1)
	if q.Append(tracks[0], i) {
		t.Fatal("append during replacement succeeded")
	}
	next := step(t, q, 1, Order, i)
	if !next.Replace || next.Entry != i.Replacement[1].ID || !slices.Equal(before, q.Entries) {
		t.Fatal("pending navigation failed to preserve both queues")
	}
	q.Fail(next, false)
	if q.Current != before[0].ID || !slices.Equal(before, q.Entries) {
		t.Fatal("failed replacement changed playback")
	}
	i = q.Select(tracks, 0)
	q.Accept(i, library.Track{Path: "a", Artist: "Unknown Artist", Album: "album", Duration: time.Minute}, Order)
	i.Replacement[0].Track.Path = "changed"
	want := tracks[0]
	want.Album, want.Duration = "album", time.Minute
	if q.Entries[0].Track != want || q.Current == before[0].ID {
		t.Fatal("tags or replacement identity lost")
	}
	q.Accept(nil, tracks[2], Order)
	if len(q.Entries) != 1 || q.Entries[0].Track != tracks[2] || q.CurrentIndex() != 0 {
		t.Fatal("direct load did not start a fresh queue")
	}
}

func TestManualAndAutomaticBoundaries(t *testing.T) {
	var q Queue
	if q.Select(nil, 0) != nil || !q.Append(tracks[0], nil) || q.Undo(nil) != -1 {
		t.Fatal("empty queue transition")
	}
	for _, mode := range []string{Order, RepeatOne, Shuffle} {
		if i, rewind, exhausted := q.Advance(mode); i != nil || rewind || exhausted {
			t.Fatal("idle append started playback")
		}
	}
	for _, mode := range []string{Order, RepeatOne} {
		q := loaded(mode)
		if i, _ := q.Step(-1, mode, nil); i != nil {
			t.Fatal("previous wrapped")
		}
		next := step(t, q, 1, mode, nil)
		if next.Entry == q.Current || next.Track.Path != q.Entries[0].Track.Path {
			t.Fatal("duplicate paths lost identity")
		}
		i, rewind, exhausted := q.Advance(mode)
		if exhausted || rewind != (mode == RepeatOne) || (rewind && i != nil) || (!rewind && (i == nil || i.Entry != next.Entry)) {
			t.Fatalf("wrong EOF decision in %s", mode)
		}
		last := step(t, q, 1, mode, next)
		q.Accept(last, last.Track, mode)
		if i, _ := q.Step(1, mode, nil); i != nil {
			t.Fatal("next wrapped")
		}
		if q.Move(2, -1) != 1 || q.CurrentIndex() != 1 {
			t.Fatal("move invalidated playing identity")
		}
		q.Remove(1, nil)
		i, rewind, _ = q.Advance(mode)
		if rewind || i == nil || i.Entry != next.Entry {
			t.Fatal("detached EOF missed successor")
		}
		q.Accept(i, i.Track, mode)
		if q.Undo(nil) != 1 || q.Current != next.Entry || q.CurrentIndex() != 2 {
			t.Fatal("undo displaced new playback")
		}
	}
}

func TestDetachedSuccessor(t *testing.T) {
	for _, stage := range []string{"playing", "pending", "accepted"} {
		t.Run(stage, func(t *testing.T) {
			q := loaded(Order)
			var pending *Intent
			index := 0
			if stage != "playing" {
				pending = step(t, q, 1, Order, nil)
				index = 1
			}
			next := q.Entries[index+1].ID
			q.Remove(index, pending)
			q.Remove(index, pending)
			if stage == "accepted" {
				q.Accept(pending, pending.Track, Order)
				pending = nil
			}
			if q.Undo(pending) != index {
				t.Fatal("undo index")
			}
			if pending != nil {
				q.Accept(pending, pending.Track, Order)
			}
			if got := step(t, q, 1, Order, nil); got.Entry != next {
				t.Fatal("detached successor lost across undo")
			}
		})
	}
	q := loaded(Order)
	tail := Load(q.Entries[2], nil, false)
	q.Remove(2, tail)
	q.Append(tracks[2], tail)
	id := q.Entries[2].ID
	if step(t, q, 1, Order, tail).Entry != id {
		t.Fatal("pending tail missed append")
	}
	q.Accept(tail, tail.Track, Order)
	if step(t, q, 1, Order, nil).Entry != id {
		t.Fatal("detached tail missed append")
	}
	q.Undo(nil)
	if q.Current != tail.Entry || q.CurrentIndex() != 2 || q.Detached != 0 {
		t.Fatal("undo did not reattach playback")
	}
}

func TestShuffleRoundsAndHistory(t *testing.T) {
	q := loaded(Shuffle)
	original := slices.Clone(q.Entries)
	previous := q.Current
	seen := map[uint64]bool{previous: true}
	for range ShuffleHistoryLimit + 10 {
		if len(seen) == len(original) {
			clear(seen)
		}
		i, rewind, exhausted := q.Advance(Shuffle)
		if i == nil || rewind || exhausted || seen[i.Entry] || i.Entry == previous {
			t.Fatal("invalid shuffle round")
		}
		q.Accept(i, i.Track, Shuffle)
		seen[i.Entry] = true
		previous = i.Entry
	}
	if len(q.Shuffle.History) != ShuffleHistoryLimit || !slices.Equal(original, q.Entries) {
		t.Fatal("unbounded history or reordered queue")
	}
	history := slices.Clone(q.Shuffle.History)
	for _, delta := range []int{-1, -1, 1, 1} {
		want := history[q.Shuffle.Cursor+delta]
		i := step(t, q, delta, Shuffle, nil)
		q.Accept(i, i.Track, Shuffle)
		if q.Current != want || !slices.Equal(q.Shuffle.History, history) {
			t.Fatal("history traversal consumed a new choice")
		}
	}
	pending := q.Select(tracks, 0)
	next := step(t, q, 1, Shuffle, pending)
	q.Accept(next, next.Track, Shuffle)
	if prev, _ := q.Step(-1, Shuffle, nil); prev != nil {
		t.Fatal("replacement retained unheard history")
	}
	q.Accept(nil, tracks[0], Shuffle)
	if step(t, q, 1, Shuffle, nil).Entry != q.Current {
		t.Fatal("single-track shuffle stopped")
	}
}

func TestProvisionalShuffle(t *testing.T) {
	q := loaded(Order)
	first := q.Current
	i := step(t, q, 1, Order, nil)
	q.ResetShuffle(i)
	next := step(t, q, 1, Shuffle, i)
	if next.Entry == first || next.Entry == i.Entry {
		t.Fatal("mode change repeated a pending choice")
	}
	if step(t, q, -1, Shuffle, next).Entry != first {
		t.Fatal("previous skipped heard entry")
	}
	for range 10 {
		next = step(t, q, 1, Shuffle, next)
		if next.Entry == first {
			t.Fatal("unheard round advanced")
		}
	}
	q.Accept(next, next.Track, Shuffle)
	if !slices.Equal(q.Shuffle.History, []uint64{first, next.Entry}) {
		t.Fatal("unheard selection leaked into history")
	}
	last := step(t, q, 1, Shuffle, nil)
	if last.Entry == first || last.Entry == next.Entry {
		t.Fatal("unheard reservation lost")
	}
	q.Accept(last, last.Track, Shuffle)
	pending := step(t, q, 1, Shuffle, nil)
	for _, id := range []uint64{last.Entry, next.Entry, first} {
		pending = step(t, q, -1, Shuffle, pending)
		if pending.Entry != id {
			t.Fatal("rapid previous skipped history")
		}
	}
	q.ResetShuffle(pending)
	if pending.Shuffle != nil || !slices.Equal(q.Shuffle.History, []uint64{last.Entry}) {
		t.Fatal("reset anchored on pending selection")
	}
}

func TestShuffleFailureRecovery(t *testing.T) {
	for _, immediate := range []bool{false, true} {
		q := loaded(Shuffle)
		first := q.Current
		next := step(t, q, 1, Shuffle, nil)
		q.Fail(next, immediate)
		if (q.Current == 0) != immediate {
			t.Fatal("switch policy ignored")
		}
		other := step(t, q, 1, Shuffle, nil)
		if other.Entry == first || other.Entry == next.Entry {
			t.Fatal("failed entry not deferred")
		}
		q.Fail(other, immediate)
		if i, exhausted := q.Step(1, Shuffle, nil); i != nil || !exhausted {
			t.Fatal("failure streak did not stop")
		}
		retry := step(t, q, 1, Shuffle, nil)
		q.Accept(retry, retry.Track, Shuffle)
		if step(t, q, -1, Shuffle, nil).Entry != first {
			t.Fatal("failure lost last heard entry")
		}
	}
}

func TestSnapshotIsolation(t *testing.T) {
	q := loaded(Shuffle)
	i := step(t, q, 1, Shuffle, nil)
	q.Remove(2, i)
	q.Removed.Pending = i
	q.ShuffleFailed = map[uint64]bool{1: true}
	c := q.Snapshot()
	copyIntent := i.Clone()
	if c.Shuffle.Random != nil || c.Removed.Pending != nil || copyIntent.Shuffle.Random != nil {
		t.Fatal("snapshot retained live reference")
	}
	c.Entries[0].ID = 0
	c.Removed.Entry.ID = 0
	c.Shuffle.History[0] = 0
	clear(c.ShuffleFailed)
	copyIntent.Shuffle.Pending[0] = 0
	copyIntent.Replacement[0].ID = 0
	if q.Entries[0].ID == 0 || q.Removed.Entry.ID == 0 || q.Shuffle.History[0] == 0 || !q.ShuffleFailed[1] || i.Shuffle.Pending[0] == 0 || i.Replacement[0].ID == 0 {
		t.Fatal("snapshot mutations leaked")
	}
}

func TestRandomEditsDuringPlayback(t *testing.T) {
	r := rand.New(rand.NewPCG(12, 34)) // #nosec G404 -- repeatable edit sequence.
	ops := make([]byte, 10000)
	for n := range ops {
		ops[n] = byte(r.Uint32() & 0xff)
	}
	checkQueueEdits(t, ops)
}

func FuzzQueueEdits(f *testing.F) {
	f.Add([]byte{4, 8, 7, 5, 8, 9, 6})
	f.Add([]byte{1, 1, 2, 8, 7, 1, 0})
	f.Add([]byte{5, 8, 8, 6, 8, 6, 8, 7})
	f.Fuzz(func(t *testing.T, ops []byte) {
		// A long append-only input would make identity checks quadratic.
		checkQueueEdits(t, ops[:min(len(ops), 512)])
	})
}

func checkQueueEdits(t *testing.T, ops []byte) {
	t.Helper()
	mode := Order
	q := loaded(mode)
	random := rand.New(rand.NewPCG(1, 2)) // #nosec G404 -- replay shuffle choices from fuzz cases.
	var pending *Intent
	for n, op := range ops {
		arg := int(op) / 12
		index := arg%(len(q.Entries)+2) - 1
		switch op % 12 {
		case 0:
			q.Append(tracks[0], pending)
		case 1:
			q.Remove(index, pending)
		case 2:
			q.Undo(pending)
		case 3:
			q.Move(index, arg%3-1)
		case 4:
			pending = q.Select(tracks, index)
		case 5:
			mode = []string{Shuffle, Order, RepeatOne}[arg%3]
			q.ResetShuffle(pending)
			q.Shuffle.Random = random
		case 6:
			if pending != nil {
				q.Fail(pending, arg%2 == 0)
				pending = nil
			}
		case 7:
			if pending != nil {
				q.Accept(pending, pending.Track, mode)
				pending = nil
			}
		case 8, 9:
			if next, _ := q.Step(1-2*int(op%2), mode, pending); next != nil {
				pending = next
			}
		case 10:
			if pending == nil {
				next, rewind, _ := q.Advance(mode)
				if rewind != (mode == RepeatOne && q.Current != 0) || (rewind && next != nil) {
					t.Fatalf("edit %d invalid EOF decision", n)
				}
				pending = next
			}
		case 11:
			if index >= 0 && index < len(q.Entries) {
				pending = Load(q.Entries[index], nil, false)
			}
		}
		live := map[uint64]bool{}
		for _, e := range q.Entries {
			if e.ID == 0 || e.ID > q.Sequence || live[e.ID] {
				t.Fatalf("edit %d invalid ID %d", n, e.ID)
			}
			live[e.ID] = true
		}
		if (q.Current != 0 && (!live[q.Current] || q.Detached != 0)) || live[q.Detached] || (q.DetachedNext != 0 && !live[q.DetachedNext]) || q.CurrentIndex() != Index(q.Entries, q.Current) {
			t.Fatalf("edit %d inconsistent queue %+v", n, q)
		}
		if len(q.Shuffle.History) > ShuffleHistoryLimit || (len(q.Shuffle.History) > 0 && (q.Shuffle.Cursor < 0 || q.Shuffle.Cursor >= len(q.Shuffle.History) || q.Shuffle.History[q.Shuffle.Cursor] != q.Shuffle.Heard)) {
			t.Fatalf("edit %d inconsistent history %+v", n, q.Shuffle)
		}
		if pending != nil && pending.Replace && Index(pending.Replacement, pending.Entry) < 0 {
			t.Fatalf("edit %d pending target missing from replacement", n)
		}
		if pending != nil && !pending.Replace && (pending.Detached == live[pending.Entry] || (pending.DetachedNext != 0 && !live[pending.DetachedNext])) {
			t.Fatalf("edit %d inconsistent pending %+v", n, pending)
		}
	}
}

func TestModeOrderAndInvalidNavigation(t *testing.T) {
	modes := Modes()
	modes[0] = ""
	if !slices.Equal(Modes(), []string{"order", "repeat_one", "shuffle"}) {
		t.Fatal("caller mutated cycling order")
	}
	q := loaded(Shuffle)
	for _, delta := range []int{-2, 0, 2} {
		next, exhausted := q.Step(delta, Shuffle, nil)
		if next.Clone() != nil || exhausted {
			t.Fatalf("invalid step %d changed playback", delta)
		}
	}
}

func TestShuffleOnlyHeardEntryLeftInBag(t *testing.T) {
	// Walking history can revisit the one unplayed item left in a fresh
	// round. Prefer any unheard reservation before starting the next round.
	for _, reserved := range []bool{false, true} {
		q := loaded(Shuffle)
		other, last := q.Entries[1].ID, q.Entries[2].ID
		q.Shuffle.Bag = []uint64{q.Current}
		q.Shuffle.Played = []uint64{last}
		if reserved {
			q.Shuffle.Pending = []uint64{other}
		} else {
			q.Shuffle.Played = append(q.Shuffle.Played, other)
		}
		next := step(t, q, 1, Shuffle, nil)
		if next.Entry == q.Current || (reserved && next.Entry != other) {
			t.Fatalf("reservation=%t chose entry %d", reserved, next.Entry)
		}
	}
}
