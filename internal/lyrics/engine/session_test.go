package engine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics/fetch"
)

func TestSessionFallbackAndReplay(t *testing.T) {
	calls := 0
	data := &lyrics.Data{Format: "online"}
	resolver, r := testResolver(func(_ context.Context, track fetch.TrackMeta, _ fetch.Opts) (*lyrics.Data, error) {
		calls++
		if track.Title != "updated" {
			t.Fatal(track)
		}
		return data, nil
	})
	s := NewSession(resolver.Provider, nil)
	local := s.Start(r, resolver.Options).Run()
	r.Track.Title = "updated"
	online, ok := s.Complete(local, r.Generation, r.Track, true)
	if !ok || !online.Online || online.Run == nil {
		t.Fatal("missing fallback")
	}
	if _, ok := s.Complete(local, r.Generation, r.Track, true); ok {
		t.Fatal("duplicate local delivery")
	}
	got, ok := s.Complete(online.Run(), r.Generation, r.Track, true)
	if !ok || got.Data != data || got.Err != nil {
		t.Fatal(got)
	}
	s.Cancel()
	r.Generation++
	replay, ok := s.Complete(s.Start(r, resolver.Options).Run(), r.Generation, r.Track, true)
	if !ok || replay.Run != nil || replay.Data != data || calls != 1 {
		t.Fatal("session hit lost")
	}
	s.Invalidate()
	retry, _ := s.Complete(s.Start(r, resolver.Options).Run(), r.Generation, r.Track, true)
	if retry.Run == nil {
		t.Fatal("policy change retained cached hit")
	}
	s.Cancel()
}

func TestSessionOnlyCurrentAutomaticMissFallsBack(t *testing.T) {
	_, r := testResolver(nil)
	s := NewSession(nil, nil)
	old := s.Start(r, fetch.Opts{}).Run()
	current := s.Start(r, fetch.Opts{}).Run()
	if _, ok := s.Complete(old, r.Generation, r.Track, true); ok {
		t.Fatal("superseded miss")
	}
	if _, ok := s.Complete(current, r.Generation+1, r.Track, true); ok {
		t.Fatal("old generation")
	}
	for _, mode := range []Mode{Automatic, LocalOnly} {
		r.Mode = mode
		result := s.Start(r, fetch.Opts{}).Run()
		step, ok := s.Complete(result, r.Generation, r.Track, mode == LocalOnly)
		if !ok || step.Online || step.Run != nil {
			t.Fatal("unexpected online fallback")
		}
	}
}

func TestSessionCancellationAndCooldown(t *testing.T) {
	resolver, r := testResolver(func(context.Context, fetch.TrackMeta, fetch.Opts) (*lyrics.Data, error) {
		return &lyrics.Data{}, nil
	})
	r.Mode = OnlineOnly
	s := NewSession(resolver.Provider, resolver.Options.RateLimit)
	old := s.Start(r, resolver.Options)
	s.Cancel()
	if _, _, ok := s.cache.Lookup(r.Signature()); ok {
		t.Fatal("reservation leaked")
	}
	newer := s.Start(r, resolver.Options)
	late := old.Run()
	if !errors.Is(late.err, context.Canceled) {
		t.Fatal(late.err)
	}
	if _, ok := s.Complete(late, r.Generation, r.Track, true); ok {
		t.Fatal("accepted canceled result")
	}
	if state, _, ok := s.cache.Lookup(r.Signature()); !ok || state != fetch.CachePending {
		t.Fatal("lost newer reservation")
	}
	if _, ok := s.Complete(newer.Run(), r.Generation, fetch.TrackMeta{}, true); ok {
		t.Fatal("signature mismatch")
	}
	if err := resolver.Options.RateLimit.SetRateLimited(resolver.Options.BaseURL, time.Hour); err != nil {
		t.Fatal(err)
	}
	s.Invalidate()
	blocked := s.Start(r, resolver.Options)
	if !blocked.Rejected || !errors.Is(blocked.Err, fetch.ErrRateLimited) || blocked.RetryAfter <= 0 || blocked.Run != nil {
		t.Fatal("cooldown lost")
	}
}

// A provider may finish despite cancellation. Even a retry with the same
// signature and generation must retain ownership of its cached document.
func TestSessionLateProviderCannotReplaceRetry(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	fresh := &lyrics.Data{Format: "fresh"}
	resolver, r := testResolver(func(ctx context.Context, _ fetch.TrackMeta, _ fetch.Opts) (*lyrics.Data, error) {
		select {
		case <-started:
			return fresh, nil
		default:
			close(started)
			<-release
			if ctx.Err() == nil {
				t.Error("provider did not observe cancellation")
			}
			return &lyrics.Data{Format: "obsolete"}, nil
		}
	})
	r.Mode = OnlineOnly
	s := NewSession(resolver.Provider, nil)
	old := s.Start(r, resolver.Options)
	done := make(chan Result, 1)
	go func() { done <- old.Run() }()
	<-started
	retry := s.Start(r, resolver.Options)
	mounted, ok := s.Complete(retry.Run(), r.Generation, r.Track, true)
	close(release)
	late := <-done
	if !ok || mounted.Data != fresh {
		t.Fatal("retry did not mount")
	}
	if _, ok := s.Complete(late, r.Generation, r.Track, true); ok {
		t.Fatal("late result accepted")
	}
	if _, data, ok := s.cache.Lookup(r.Signature()); !ok || data != fresh {
		t.Fatal("late provider replaced retry")
	}
}
