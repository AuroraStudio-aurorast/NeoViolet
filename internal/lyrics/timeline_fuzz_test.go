package lyrics

import (
	"testing"
	"time"
)

// Compare the index against a linear scan on arbitrary overlaps, duplicate
// starts and singer filters. Every cue in this corpus has an explicit end.
func FuzzTimeline(f *testing.F) {
	f.Add([]byte{1, 5, 0, 2, 0, 8}, int64(2), true)
	f.Add([]byte{}, int64(-1), false)
	f.Fuzz(func(t *testing.T, b []byte, when int64, filter bool) {
		if len(b) > 2048 {
			return
		}
		var d Data
		var start time.Duration
		for i := 0; i+1 < len(b); i += 2 {
			start += time.Duration(b[i] % 4)
			d.Lines = append(d.Lines, LyricLine{Time: start, End: start + 1 + time.Duration(b[i+1]), Agent: []string{"a", "b"}[b[i]%2]})
		}
		agent := ""
		if filter {
			agent = "a"
		}
		at := time.Duration(when % 4096)
		view := NewTimeline(&d, agent)
		got := view.At(at).Active
		for _, line := range d.Lines {
			if (agent == "" || line.Agent == agent) && line.Time <= at && line.End > at {
				if len(got) == 0 || got[0].Time != line.Time || got[0].End != line.End || got[0].Agent != line.Agent {
					t.Fatal("missing or reordered cue")
				}
				got = got[1:]
			}
		}
		if len(got) != 0 {
			t.Fatal("unexpected active cue")
		}
		for _, idx := range view.Context(at, 3) {
			if idx < 0 || idx >= len(d.Lines) {
				t.Fatal("invalid context index")
			}
		}
	})
}
