package lyrics

import (
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"
)

// The independent quadratic reference resolves each cue against the next
// distinct start before filtering. Query backwards too, as after a seek.
func TestTimelineAgainstReference(t *testing.T) {
	d := &Data{}
	for i := 0; i < 150; i++ {
		start := time.Duration(i/3) * time.Second
		end := start + time.Duration((i*13)%9)*time.Second
		if i%5 == 0 {
			end = 0
		}
		d.Lines = append(d.Lines, LyricLine{Time: start, End: end, Agent: []string{"a", "b", ""}[i%3], Text: fmt.Sprint(i)})
	}
	for _, agent := range []string{"", "a", "b", "missing"} {
		view := NewTimeline(d, agent)
		for elapsed := 60 * time.Second; elapsed >= -time.Second; elapsed -= 500 * time.Millisecond {
			var active []LyricLine
			for i, l := range d.Lines {
				if l.Time > elapsed || agent != "" && l.Agent != agent {
					continue
				}
				if l.End <= l.Time {
					for _, n := range d.Lines[i+1:] {
						if n.Time > l.Time {
							l.End = n.Time
							break
						}
					}
				}
				if l.End <= l.Time || elapsed < l.End {
					active = append(active, d.Lines[i])
				}
			}
			if got := view.At(elapsed); !reflect.DeepEqual(got.Active, active) {
				t.Fatalf("%s, %v: got %v want %v", agent, elapsed, got.Active, active)
			}
		}
	}
}

func TestTimelineGapAndOverlay(t *testing.T) {
	d := &Data{Lines: []LyricLine{
		{Time: 1, End: 20, Agent: "a"}, {Time: 1, End: 20, Agent: "b"},
		{Time: 2, End: 4}, {Time: 5, End: 7}, {Time: 8, End: 9}, {Time: 10, End: 15},
		{Time: 32, Agent: "a"}, {Time: 33, Agent: "b"}, {Time: 35, Agent: "a"},
	}}
	view := NewTimeline(d, "a")
	if got := view.At(22); got.Gap != 12 || got.Next != 6 || got.Index != -1 {
		t.Fatalf("gap: %+v", got)
	}
	if got := view.At(33); got.Gap != 2 || got.Next != 8 {
		t.Fatalf("implicit gap: %+v", got)
	}
	if got := view.At(12); got.Index != 0 || len(got.Active) != 1 {
		t.Fatalf("filtered: %+v", got)
	}
	if got := view.Context(22, 2); !slices.Equal(got, []int{0, 1, 4, 5, 6, 7}) {
		t.Fatalf("gap voices: %v", got)
	}
	if got := view.Context(12, 1); !slices.Equal(got, []int{0, 1, 5, 6}) {
		t.Fatalf("active voices: %v", got)
	}
}

func TestDocumentRolesAndUntimed(t *testing.T) {
	plain := parseAndReturn("Intro\nVerse", "audio.mp3")
	doc := plain.Document()
	if doc.Origin.Source != Embedded || doc.Origin.Format != "plain" || len(doc.Cues) != 2 || doc.Cues[1].Timed || doc.Cues[1].Start != 0 || plain.Lines[1].Time != 5*time.Second {
		t.Fatalf("plain: %+v", doc)
	}
	tt := ttmlToData(ttmlSampleDoc(t), "song.ttml").Document()
	if len(tt.Cues[1].Parts) != 3 {
		t.Fatal(tt.Cues[1])
	}
	for i, role := range []Role{Original, Background, Translation} {
		part := tt.Cues[1].Parts[i]
		if part.Role != role || (len(part.Words) > 0) != (i == 0) {
			t.Fatalf("part %d: %+v", i, part)
		}
	}
}

func TestParserDescriptorsConcurrent(t *testing.T) {
	desc, _ := Format("ttml")
	desc.Extensions[0] = ".bad"
	other, _ := Format("ttml")
	if other.Extensions[0] != ".ttml" {
		t.Fatal("mutable descriptor escaped")
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := parseSMI(testSMIMultiLang)
			if err != nil || d.Lines[0].Agent != "v1" {
				t.Errorf("SMI %v, %v", d, err)
			}
		}()
	}
	wg.Wait()
}

func BenchmarkTimeline(b *testing.B) {
	for _, n := range []int{100, 10000, 100000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			d := &Data{Lines: make([]LyricLine, n)}
			for i := range d.Lines {
				d.Lines[i] = LyricLine{Time: time.Duration(i) * time.Second, Text: "voice"}
			}
			d.Lines[0].End = time.Duration(n) * time.Second
			view := NewTimeline(d, "")
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				elapsed := time.Duration(i%n) * time.Second
				_ = view.At(elapsed)
				_ = view.Context(elapsed, 2)
			}
		})
	}
}
