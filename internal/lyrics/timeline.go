package lyrics

import (
	"math"
	"sort"
	"strings"
	"time"
)

// Timeline indexes immutable, time-sorted lines. Agent selection belongs to
// each consumer. An unbounded cue still ends at the next distinct start in
// the original document, even when that next singer is hidden.
type Timeline struct {
	data     *Data
	agent    string
	all      *Timeline
	visible  []VisibleLine
	labels   []bool
	starts   []int // first line of each distinct start
	labelDue []bool
	next     []int
	// A segment tree of exclusive ends lets queries skip expired ranges even
	// when a sustained voice overlaps thousands of shorter cues.
	maxEnd []time.Duration
}

// NewTimeline builds a reusable index for a display filter.
func NewTimeline(d *Data, agent string) *Timeline {
	t := &Timeline{data: d, agent: agent}
	if d == nil || len(d.Lines) == 0 {
		return t
	}
	if agent != "" {
		t.all = NewTimeline(d, "")
	}
	n := len(d.Lines)
	t.maxEnd = make([]time.Duration, 4*n)
	t.next = make([]int, n+1)
	t.next[n] = n
	t.labelDue = make([]bool, n)
	last := ""
	for i, l := range d.Lines {
		if i == 0 || d.Lines[i-1].Time != l.Time {
			t.starts = append(t.starts, i)
		}
		if agent != "" && agent != l.Agent {
			continue
		}
		if l.Agent != "" && l.Agent != last {
			t.labelDue[i] = true
			last = l.Agent
		}
		if l.Agent != "" || strings.TrimSpace(l.Text) != "" {
			t.visible = append(t.visible, VisibleLine{Index: i, Line: l})
			t.labels = append(t.labels, t.labelDue[i])
		}
	}
	// Visit right-to-left so the next distinct start is already known.
	limit := time.Duration(math.MaxInt64)
	var build func(int, int, int) time.Duration
	build = func(node, lo, hi int) time.Duration {
		if hi-lo == 1 {
			l := d.Lines[lo]
			if hi < n && d.Lines[hi].Time > l.Time {
				limit = d.Lines[hi].Time
			}
			t.next[lo] = t.next[hi]
			if agent == "" || agent == l.Agent {
				t.next[lo] = lo
				end := l.End
				if end <= l.Time {
					end = limit
				}
				t.maxEnd[node] = end
			}
		} else {
			mid := (lo + hi) / 2
			right := build(2*node+1, mid, hi)
			t.maxEnd[node] = max(right, build(2*node, lo, mid))
		}
		return t.maxEnd[node]
	}
	build(1, 0, n)
	return t
}

// Matches checks whether a view can reuse this index.
func (t *Timeline) Matches(d *Data, agent string) bool {
	return t != nil && t.data == d && t.agent == agent
}

// VisibleLines and Labels are read-only parallel slices for panel rendering.
func (t *Timeline) VisibleLines() []VisibleLine { return t.visible }

// Labels marks singer changes among the visible lines.
func (t *Timeline) Labels() []bool { return t.labels }

// Position contains original document indices. Index is set only for a
// single active cue. Next is set in gaps, len(Lines) past the last cue.
type Position struct {
	Active      []LyricLine
	Index, Next int
	Gap         time.Duration
}

// visit returns all overlapping cues in document order, and the latest
// effective end of any expired range preceding the query.
func (t *Timeline) visit(elapsed time.Duration, emit func(int)) (int, time.Duration) {
	lines := t.data.Lines
	stop := sort.Search(len(lines), func(i int) bool { return lines[i].Time > elapsed })
	var prev time.Duration
	var walk func(int, int, int)
	walk = func(node, lo, hi int) {
		if lo >= stop {
			return
		}
		if t.maxEnd[node] <= elapsed {
			prev = max(prev, t.maxEnd[node])
			return
		}
		if hi-lo == 1 {
			emit(lo)
			return
		}
		mid := (lo + hi) / 2
		walk(2*node, lo, mid)
		walk(2*node+1, mid, hi)
	}
	walk(1, 0, len(lines))
	return t.next[stop], prev
}

// At finds active lines or the neighboring gap at a playback position.
func (t *Timeline) At(elapsed time.Duration) Position {
	p := Position{Index: -1, Next: -1}
	if len(t.next) == 0 {
		return p
	}
	next, prev := t.visit(elapsed, func(i int) {
		p.Index = i
		p.Active = append(p.Active, t.data.Lines[i])
	})
	if len(p.Active) != 1 {
		p.Index = -1
	}
	if len(p.Active) == 0 {
		p.Next = next
		if next < len(t.data.Lines) {
			p.Gap = t.data.Lines[next].Time - prev
		}
	}
	return p
}

// Context returns all voices at active starts plus nearby start groups.
// In a gap include sustained voices that ended at the gap boundary.
func (t *Timeline) Context(elapsed time.Duration, radius int) []int {
	if t.all != nil {
		return t.all.Context(elapsed, radius)
	}
	if len(t.next) == 0 {
		return nil
	}
	lines := t.data.Lines
	var groups []int
	collect := func(i int) {
		group := sort.SearchInts(t.starts, i)
		if group == len(t.starts) || t.starts[group] != i {
			group--
		}
		if len(groups) == 0 || groups[len(groups)-1] != group {
			groups = append(groups, group)
		}
	}
	next, prev := t.visit(elapsed, collect)
	first := sort.SearchInts(t.starts, next)
	last := first
	if len(groups) > 0 {
		first, last = groups[0], groups[len(groups)-1]+1
	} else if prev > 0 {
		t.visit(prev-1, collect)
	}
	var indices []int
	add := func(g int) {
		end := len(lines)
		if g+1 < len(t.starts) {
			end = t.starts[g+1]
		}
		for i := t.starts[g]; i < end; i++ {
			indices = append(indices, i)
		}
	}
	start := first - min(first, max(radius, 0))
	for _, g := range groups {
		if g < start {
			add(g)
		}
	}
	for g := start; g < first; g++ {
		add(g)
	}
	for _, g := range groups {
		if g >= first {
			add(g)
		}
	}
	for g := last; g < last+min(len(t.starts)-last, max(radius, 0)); g++ {
		add(g)
	}
	return indices
}

// LabelDue checks for a singer change in the unfiltered document.
func (t *Timeline) LabelDue(i int) bool {
	if t.all != nil {
		return t.all.LabelDue(i)
	}
	return t.labelDue[i]
}

// ImplicitEnd returns the next distinct cue start or zero for the last group.
func (t *Timeline) ImplicitEnd(i int) time.Duration {
	group := sort.SearchInts(t.starts, i+1)
	if group == len(t.starts) {
		return 0
	}
	return t.data.Lines[t.starts[group]].Time
}
