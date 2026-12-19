package queue

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
)

func BenchmarkQueue(b *testing.B) {
	for _, size := range []int{32, 4096} {
		b.Run(fmt.Sprintf("entries=%d", size), func(b *testing.B) {
			var q Queue
			intent := q.Select(make([]library.Track, size), size/2)
			q.Accept(intent, intent.Track, Order)
			b.Run("current", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					q.CurrentIndex()
				}
			})
			b.Run("snapshot", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					q.Snapshot()
				}
			})
			b.Run("order", func(b *testing.B) {
				b.ReportAllocs()
				delta := 1
				for b.Loop() {
					i, _ := q.Step(delta, Order, nil)
					q.Accept(i, i.Track, Order)
					delta = -delta
				}
			})
			b.Run("shuffle", func(b *testing.B) {
				b.ReportAllocs()
				q.ResetShuffle(nil)
				q.Shuffle.Random = rand.New(rand.NewPCG(1, 2)) // #nosec G404 -- benchmark fixture.
				for b.Loop() {
					i, _, _ := q.Advance(Shuffle)
					q.Accept(i, i.Track, Shuffle)
				}
			})
		})
	}
}
