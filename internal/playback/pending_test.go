package playback

import (
	"context"
	"sync"
	"testing"
)

func TestPendingCancelDelivery(t *testing.T) {
	for range 100 {
		ctx, cancel := context.WithCancel(t.Context())
		p := NewPending(nil, cancel)
		track := &track{}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); p.Cancel() }()
		go func() { defer wg.Done(); p.Deliver(track) }()
		wg.Wait()
		p.Cancel()
		if p.Claim() || ctx.Err() == nil || track.closed != 1 {
			t.Fatal("lost cancellation or player ownership")
		}
	}
}
func TestPendingClaimIsExclusive(t *testing.T) {
	p := NewPending(nil, nil)
	track := &track{}
	if !p.Deliver(track) || !p.Claim() || p.Claim() {
		t.Fatal("candidate must transfer exactly once")
	}
	p.Cancel()
	if track.closed != 0 {
		t.Fatal("closing pending request released an accepted track")
	}
}
