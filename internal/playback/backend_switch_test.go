package playback

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
)

func backendController(t *testing.T, current, candidate *controllerPlayer) *Controller {
	t.Helper()
	c := controllerWithPlayers(t, current)
	c.Backend = "first"
	c.Resolve = func(name, _ string) (PlayerFactory, error) {
		switch name {
		case "first":
			return func(Options) LoadablePlayer { return &controllerPlayer{title: "first"} }, nil
		case "second":
			return func(Options) LoadablePlayer { return candidate }, nil
		}
		return nil, errors.New("unknown backend")
	}
	return c
}

func TestBackendSwitchKeepsTrack(t *testing.T) {
	for _, playing := range []bool{true, false} {
		current, next := &controllerPlayer{title: "original"}, &controllerPlayer{title: "different"}
		c := backendController(t, current, next)
		c.Immediate = true
		before := completeLoad(t, c, c.Submit(Command{Kind: Select, Tracks: []library.Track{{Path: "song"}, {Path: "other"}}}))
		r := c.Submit(Command{Kind: SwitchBackend, Backend: "second"})
		if r.Event != SwitchingBackend || !r.Snapshot.Loading || r.Snapshot.LoadID <= before.LoadID || r.Snapshot.TrackID != before.TrackID || r.Work == nil {
			t.Fatalf("switch did not start: %+v", r)
		}
		msg := r.Work()
		if current.closed != 0 || !current.playing || next.playing || next.source.Path != "song" {
			t.Fatal("preparation interfered with playback or reopened a decoder cache")
		}
		if !playing {
			c.Submit(Command{Kind: Pause})
		}
		preset := EffectsSettings{Pan: .5}
		c.Submit(Command{Kind: SetEffects, Effects: preset})
		c.Submit(Command{Kind: SetVolume, Volume: .4})
		current.position = 15 * time.Second
		done := c.Complete(msg)
		s := done.Snapshot
		if done.Event != BackendSwitched || done.Err != nil || s.Loading || s.Backend != "second" || s.NextBackend != "second" || current.closed != 1 || c.Player != next {
			t.Fatalf("switch failed: %+v", done)
		}
		if s.TrackID != before.TrackID || s.QueueRevision != before.QueueRevision || s.Title != before.Title || s.Cover != before.Cover || s.SeekRevision != before.SeekRevision {
			t.Fatal("switch changed track identity")
		}
		if next.effects != preset || next.volume != .4 || next.playing != playing || s.IsPlaying != playing || s.Elapsed != current.position || s.Progress != .25 {
			t.Fatal("switch lost intervening transport changes")
		}
		next.ended = true
		if r := c.Submit(Command{Kind: Poll}); r.Event != Loading {
			t.Fatal("replacement EOF did not advance")
		}
	}
}

func TestBackendSwitchRollback(t *testing.T) {
	for _, step := range []string{"open", "seek", "play", "outside duration", "EOF", "superseded"} {
		t.Run(step, func(t *testing.T) {
			current, next := new(controllerPlayer), new(controllerPlayer)
			c := backendController(t, current, next)
			before := completeLoad(t, c, c.Submit(Command{Kind: Open, Path: "song", Position: time.Second}))
			failure := errors.New("replacement failed")
			switch step {
			case "open":
				next.openErr = failure
			case "seek":
				next.seekErr = failure
			case "play":
				next.startErr = failure
			case "outside duration":
				current.position = time.Minute
			}
			msg := c.Submit(Command{Kind: SwitchBackend, Backend: "second"}).Work()
			if step == "EOF" {
				current.ended = true
			}
			if step == "superseded" {
				c.Submit(Command{Kind: Open, Path: "other"})
			}
			r := c.Complete(msg)
			s := r.Snapshot
			if s.Backend != "first" || s.NextBackend != "first" || s.TrackID != before.TrackID || current.closed != 0 || !current.playing || next.closed != 1 {
				t.Fatalf("rollback failed: %+v", r)
			}
			if step == "superseded" {
				if r.Event != Unchanged || !s.Loading {
					t.Fatal("stale result displaced the next open")
				}
			} else if r.Event != BackendSwitchFailed || r.Err == nil || s.Loading || s.QueueRevision != before.QueueRevision {
				t.Fatalf("failed switch reported incorrectly: %+v", r)
			}
			if step == "EOF" && c.Submit(Command{Kind: Poll}).Event == Unchanged {
				t.Fatal("switch consumed EOF")
			}
		})
	}
}

func TestBackendSelectionWithoutHandoff(t *testing.T) {
	for _, path := range []string{"", "song", "-", "https://example.org/song?token=secret"} {
		current, next := new(controllerPlayer), new(controllerPlayer)
		c := backendController(t, current, next)
		c.Input = func(context.Context) ([]byte, error) { return []byte("audio"), nil }
		if path != "" {
			completeLoad(t, c, c.Submit(Command{Kind: Open, Path: path}))
		}
		before := c.Snapshot()
		name := "second"
		if path == "song" {
			name = "first"
		}
		r := c.Submit(Command{Kind: SwitchBackend, Backend: name})
		if r.Event != BackendSwitched || r.Work != nil || r.Snapshot.Backend != before.Backend || r.Snapshot.NextBackend != name || r.Snapshot.LoadID != before.LoadID || current.closed != 0 {
			t.Fatalf("unexpected handoff for %q: %+v", path, r)
		}
		if s := completeLoad(t, c, c.Submit(Command{Kind: Open, Path: "next"})); s.Backend != name || name == "second" && c.Player != next {
			t.Fatal("next load ignored selection")
		}
	}
}

func TestNextBackendDuringPreparation(t *testing.T) {
	current, next := new(controllerPlayer), new(controllerPlayer)
	c := backendController(t, current, next)
	open := c.Submit(Command{Kind: Open, Path: "song"})
	cmd := Command{Kind: SwitchBackend, Backend: "second"}
	if r := c.Submit(cmd); r.Event != BackendSwitchFailed || r.Err == nil {
		t.Fatal("live switch displaced an open")
	}
	if r := c.Submit(Command{Kind: SwitchBackend, Backend: "second", NextOnly: true}); r.Err != nil || !r.Snapshot.Loading {
		t.Fatal("settings could not change during open")
	}
	if s := completeLoad(t, c, open); s.Backend != "first" || s.NextBackend != "second" || c.Player != current {
		t.Fatal("pending open changed factory")
	}
	live := c.Submit(cmd)
	c.Submit(Command{Kind: SwitchBackend, Backend: "first", NextOnly: true})
	if r := c.Complete(live.Work()); r.Event != BackendSwitched || r.Snapshot.Backend != "second" || r.Snapshot.NextBackend != "first" || c.Player != next {
		t.Fatalf("switch overwrote newer settings: %+v", r)
	}
	if s := completeLoad(t, c, c.Submit(Command{Kind: Open, Path: "other"})); s.Title != "first" || s.Backend != "first" {
		t.Fatal("subsequent open ignored latest setting")
	}
}

func TestEngineBackendEvents(t *testing.T) {
	c := backendController(t, new(controllerPlayer), new(controllerPlayer))
	e := NewEngine(c)
	defer e.Close()
	sub := e.Subscribe()
	defer sub.Close()
	for _, name := range []string{"invalid", "second"} {
		r := e.Submit(Command{Kind: ValidateBackend, Backend: name})
		if r.Event != Unchanged || (r.Err != nil) != (name == "invalid") || r.Snapshot.NextBackend != "first" {
			t.Fatalf("validation changed selection: %+v", r)
		}
	}
	e.Submit(Command{Kind: SwitchBackend, Backend: "invalid"})
	e.Submit(Command{Kind: SwitchBackend, Backend: "first", NextOnly: true})
	e.Submit(Command{Kind: Open, Path: "song"})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if r, ok := sub.Next(ctx); !ok || r.Event != Loading {
		t.Fatalf("synchronous choice leaked into events: %+v", r)
	}
	before := expectEvent(t, sub, Accepted)
	if r := e.Submit(Command{Kind: SwitchBackend, Backend: "second"}); r.Work != nil || r.Event != SwitchingBackend {
		t.Fatal("engine did not schedule handoff")
	}
	expectEvent(t, sub, SwitchingBackend)
	if s := expectEvent(t, sub, BackendSwitched); s.TrackID != before.TrackID || s.Backend != "second" || e.Snapshot().Loading {
		t.Fatal("engine lost the handoff")
	}
}

type blockedBackendPlayer struct {
	engineTestPlayer
	started chan struct{}
}

func (p *blockedBackendPlayer) OpenContext(ctx context.Context, _ string) error {
	close(p.started)
	<-ctx.Done()
	return ctx.Err()
}

func TestEngineOpenCancelsBackendSwitch(t *testing.T) {
	blocked := &blockedBackendPlayer{started: make(chan struct{})}
	e := NewEngine(&Controller{
		Backend: "first",
		Factory: func(Options) LoadablePlayer { return new(engineTestPlayer) },
		Resolve: func(string, string) (PlayerFactory, error) {
			return func(Options) LoadablePlayer { return blocked }, nil
		},
	})
	defer e.Close()
	sub := e.Subscribe()
	defer sub.Close()
	e.Submit(Command{Kind: Open, Path: "song"})
	expectEvent(t, sub, Accepted)
	switching := e.Submit(Command{Kind: SwitchBackend, Backend: "second"})
	select {
	case <-blocked.started:
	case <-time.After(3 * time.Second):
		t.Fatal("switch preparation did not start")
	}
	e.Submit(Command{Kind: Open, Path: "new"})
	if s := expectEvent(t, sub, Canceled); s.LoadID != switching.Snapshot.LoadID {
		t.Fatal("incorrect cancellation")
	}
	if s := expectEvent(t, sub, Accepted); s.Path != "new" || s.Backend != "first" || s.NextBackend != "first" {
		t.Fatal("canceled switch displaced the selected factory")
	}
	e.Close()
	if !blocked.closedFlag.Load() {
		t.Fatal("canceled worker leaked its player")
	}
}
