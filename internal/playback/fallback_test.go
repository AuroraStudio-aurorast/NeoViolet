package playback

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/media"
)

type failingTransport struct {
	controllerPlayer
	failure error
}

func (p *failingTransport) PlaybackEnd() (bool, error) { return p.failure != nil, p.failure }

func fallbackController(t *testing.T) (*Controller, *failingTransport, *controllerPlayer) {
	t.Helper()
	primary := &failingTransport{}
	backup := &controllerPlayer{}
	c := backendController(t, &primary.controllerPlayer, backup)
	c.Factory = func(Options) LoadablePlayer { return primary }
	c.Fallback = func(string) string { return "second" }
	return c, primary, backup
}

func TestUnavailableBackendRetriesOneOpen(t *testing.T) {
	for _, stage := range []string{"prepare", "play"} {
		t.Run(stage, func(t *testing.T) {
			c, p, b := fallbackController(t)
			if stage == "prepare" {
				p.openErr = ErrBackendUnavailable
			} else {
				p.startErr = ErrBackendUnavailable
			}
			c.Effects = EffectsSettings{Pan: .5}
			c.Volume = .23
			open := c.Submit(Command{Kind: Open, Path: "song", Position: 4 * time.Second})
			retry := c.Complete(open.Work())
			if retry.Event != Loading || retry.Snapshot.LoadID != open.Snapshot.LoadID || p.closed != 1 {
				t.Fatalf("lost pending open: %+v", retry)
			}
			select {
			case err := <-open.OpenResult:
				t.Fatalf("premature receipt: %v", err)
			default:
			}
			accepted := c.Complete(retry.Work())
			if accepted.Event != Accepted || accepted.FallbackFrom != "first" || accepted.Snapshot.Backend != "second" || accepted.Snapshot.NextBackend != "second" || b.position != 4*time.Second || !b.playing || b.volume != .23 || b.effects != c.Effects {
				t.Fatalf("lost state: %+v", accepted)
			}
			if err, ok := <-open.OpenResult; err != nil || !ok {
				t.Fatalf("missing receipt: %v", err)
			}
		})
	}
}

func TestRecoverLiveBackend(t *testing.T) {
	for _, mode := range []string{"playing", "paused", "pause during recovery"} {
		t.Run(mode, func(t *testing.T) {
			c, p, b := fallbackController(t)
			first := completeLoad(t, c, c.Submit(Command{Kind: Open, Path: "song"}))
			p.position = 13 * time.Second
			if mode == "paused" {
				c.Submit(Command{Kind: Pause})
			}
			p.playing = false
			p.failure = ErrBackendUnavailable
			retry := c.Submit(Command{Kind: Poll})
			if retry.Event != SwitchingBackend || retry.Work == nil {
				t.Fatalf("no recovery: %+v", retry)
			}
			if mode == "pause during recovery" {
				c.Submit(Command{Kind: Pause})
			}
			r := c.Complete(retry.Work())
			s := r.Snapshot
			if r.Event != BackendSwitched || r.FallbackFrom != "first" || s.IsPlaying != (mode == "playing") || s.TrackID != first.TrackID || s.QueueRevision != first.QueueRevision || s.Backend != "second" || b.position != p.position || p.closed != 1 {
				t.Fatalf("incorrect recovery: %+v", r)
			}
		})
	}
}

func TestFallbackGuards(t *testing.T) {
	t.Run("media error", func(t *testing.T) {
		c, p, _ := fallbackController(t)
		p.openErr = errors.New("invalid audio")
		r := c.Complete(c.Submit(Command{Kind: Open, Path: "bad"}).Work())
		if r.Event != Failed || r.Work != nil || r.Snapshot.NextBackend != "first" {
			t.Fatalf("wrong retry: %+v", r)
		}
	})
	t.Run("manual switch", func(t *testing.T) {
		c, p, b := fallbackController(t)
		completeLoad(t, c, c.Submit(Command{Kind: Open, Path: "song"}))
		b.openErr = ErrBackendUnavailable
		r := c.Complete(c.Submit(Command{Kind: SwitchBackend, Backend: "second"}).Work())
		if r.Event != BackendSwitchFailed || r.Work != nil || c.Player != p || !p.playing || p.closed != 0 || c.Backend != "first" {
			t.Fatal("manual switch displaced current track")
		}
	})
	t.Run("both failed", func(t *testing.T) {
		c, p, b := fallbackController(t)
		p.openErr = ErrBackendUnavailable
		b.openErr = ErrBackendUnavailable
		retry := c.Complete(c.Submit(Command{Kind: Open, Path: "song"}).Work())
		r := c.Complete(retry.Work())
		if r.Event != Failed || r.Work != nil || !strings.Contains(r.Err.Error(), "second fallback") || p.closed != 1 || b.closed != 1 {
			t.Fatalf("recursive retry or lost error: %+v", r)
		}
	})
	t.Run("superseded", func(t *testing.T) {
		c, p, _ := fallbackController(t)
		p.openErr = ErrBackendUnavailable
		older := c.Submit(Command{Kind: Open, Path: "old"}).Work()
		c.Submit(Command{Kind: Open, Path: "new"})
		r := c.Complete(older)
		if r.Work != nil || r.Event != Unchanged || r.Snapshot.NextBackend != "first" || p.closed != 1 {
			t.Fatal("obsolete failure changed selection")
		}
	})
}

func TestQueuedFallbackReleasesInputOnCancellation(t *testing.T) {
	c, _, _ := fallbackController(t)
	input, err := media.Buffer("stdin", []byte("buffered data"))
	if err != nil {
		t.Fatal(err)
	}
	if err := input.Materialize(t.Context(), ".wav"); err != nil {
		t.Fatal(err)
	}
	path := input.File().Name()
	old := c.prepareInput("stdin", backendLoad{name: "first"}, input)
	c.Submit(Command{Kind: Open, Path: "new"})
	if old.Work() != nil {
		t.Fatal("superseded worker ran")
	}
	// #nosec G703 -- test-owned temporary file created by Materialize.
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cache was retained: %v", err)
	}
}

func TestFailedAttemptRespectsNewerBackendSelection(t *testing.T) {
	c, p, b := fallbackController(t)
	p.openErr = ErrBackendUnavailable
	pending := c.Submit(Command{Kind: Open, Path: "song"})
	c.Submit(Command{Kind: SwitchBackend, Backend: "first", NextOnly: true})
	retry := c.Complete(pending.Work())
	done := c.Complete(retry.Work())
	if done.Snapshot.Backend != "second" || c.Player != b || done.Snapshot.NextBackend != "first" {
		t.Fatal("fallback overwrote newer preferences")
	}
}

func TestCanceledOpenNeverFallsBack(t *testing.T) {
	c, p, _ := fallbackController(t)
	p.openErr = context.Canceled
	done := c.Complete(c.Submit(Command{Kind: Open, Path: "song"}).Work())
	if !errors.Is(done.Err, context.Canceled) || done.Work != nil || c.Backend != "first" {
		t.Fatalf("canceled load selected another player: %+v", done)
	}
}

func TestFailedLiveRecoveryDropsDeadTransport(t *testing.T) {
	c, p, b := fallbackController(t)
	before := completeLoad(t, c, c.Submit(Command{Kind: Open, Path: "song"}))
	entry := c.List.Current
	p.failure = ErrBackendUnavailable
	p.playing = false
	b.openErr = errors.New("unsupported media")
	retry := c.Submit(Command{Kind: Poll})
	done := c.Complete(retry.Work())
	if done.Event != BackendSwitchFailed || done.Err == nil || done.Snapshot.HasTrack || done.Snapshot.TrackID == before.TrackID || c.List.Current != entry || p.closed != 1 || b.closed != 1 {
		t.Fatalf("invalid recovery failure: %+v", done)
	}
	if after := c.Submit(Command{Kind: Poll}); after.Event != Unchanged || after.Work != nil {
		t.Fatal("retry loop")
	}
}

func TestFallbackPolicyFollowsFailedTransport(t *testing.T) {
	c, p, _ := fallbackController(t)
	completeLoad(t, c, c.Submit(Command{Kind: Open, Path: "song"}))
	c.Submit(Command{Kind: SwitchBackend, Backend: "second", NextOnly: true})
	var failed string
	c.Fallback = func(name string) string { failed = name; return "" }
	p.failure = ErrBackendUnavailable
	r := c.Submit(Command{Kind: Poll})
	if failed != "first" || r.Event != PlaybackFailed || r.Work != nil || r.Snapshot.NextBackend != "second" {
		t.Fatalf("policy for %q: %+v", failed, r)
	}
}
