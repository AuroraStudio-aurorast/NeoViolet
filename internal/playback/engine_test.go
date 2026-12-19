package playback

import (
	"context"
	"errors"
	"image"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback/queue"
)

type engineTestPlayer struct {
	track
	path                  string
	endedFlag, closedFlag atomic.Bool
}

func (p *engineTestPlayer) OpenContext(_ context.Context, path string) error {
	p.path = path
	return nil
}
func (p *engineTestPlayer) OpenReaderContext(_ context.Context, name string, _ []byte) error {
	p.path = name
	return nil
}
func (p *engineTestPlayer) Play() error                { p.endedFlag.Store(false); return p.track.Play() }
func (p *engineTestPlayer) PlaybackEnd() (bool, error) { return p.endedFlag.Load(), nil }
func (p *engineTestPlayer) Close() error               { p.closedFlag.Store(true); return p.track.Close() }
func (p *engineTestPlayer) Title() string              { return "" }
func (p *engineTestPlayer) Album() string              { return "" }
func (p *engineTestPlayer) Artist() string             { return "" }
func (p *engineTestPlayer) CoverImage() image.Image    { return nil }

func expectEvent(t *testing.T, s *Subscription, k EventKind) Snapshot {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	for {
		r, ok := s.Next(ctx)
		if !ok {
			t.Fatalf("missing event %d", k)
		}
		if r.Err != nil {
			t.Fatal(r.Err)
		}
		if r.Event == k {
			return r.Snapshot
		}
	}
}

func TestEngineAdvancesWithoutFrontend(t *testing.T) {
	created := make(chan *engineTestPlayer, 4)
	e := NewEngine(&Controller{Mode: queue.Order, Factory: func(Options) LoadablePlayer {
		p := &engineTestPlayer{}
		created <- p
		return p
	}})
	defer e.Close()
	a, b := e.Subscribe(), e.Subscribe()
	defer a.Close()
	defer b.Close()
	r := e.Submit(Command{Kind: Select, Tracks: []library.Track{{Path: "A.wav"}, {Path: "B.wav"}, {Path: "C.wav"}}})
	if !r.Snapshot.Loading || r.Work != nil {
		t.Fatal("engine did not own preparation")
	}
	first := expectEvent(t, a, Accepted)
	player := <-created
	player.endedFlag.Store(true)
	second := expectEvent(t, a, Accepted)
	if first.Path != "A.wav" || second.Path != "B.wav" || first.TrackID == second.TrackID || !player.closedFlag.Load() {
		t.Fatal("automatic advance failed")
	}
	if expectEvent(t, b, Accepted).Path != "A.wav" || expectEvent(t, b, Accepted).Path != "B.wav" {
		t.Fatal("slow subscriber lost transitions")
	}
	q, _ := e.Queue()
	q.Entries[0].Track.Title = "mutated"
	q, _ = e.Queue()
	if q.Entries[0].Track.Title == "mutated" {
		t.Fatal("mutable queue escaped")
	}
	e.Submit(Command{Kind: SetMode, Mode: queue.RepeatOne})
	(<-created).endedFlag.Store(true)
	if repeated := expectEvent(t, a, Rewound); repeated.TrackID != second.TrackID || !repeated.IsPlaying {
		t.Fatal("repeat changed track")
	}
	old := first.TrackID
	if err := e.Submit(Command{Kind: Pause, ExpectedTrack: &old}).Err; err == nil {
		t.Fatal("obsolete command accepted")
	}
	e.Close()
	if !errors.Is(e.Submit(Command{Kind: Play}).Err, ErrClosed) {
		t.Fatal("accepted command after shutdown")
	}
}

func TestEngineShutdownInterruptsInput(t *testing.T) {
	started := make(chan struct{})
	e := NewEngine(&Controller{Input: func(ctx context.Context) ([]byte, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	sub := e.Subscribe()
	defer sub.Close()
	e.Submit(Command{Kind: Append, Tracks: []library.Track{{Path: "file"}}})
	e.Submit(Command{Kind: Open, Path: "-"})
	<-started
	closed := make(chan struct{})
	go func() { e.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("blocked input prevented shutdown")
	}
	expectEvent(t, sub, Canceled)
	if _, ok := sub.Next(t.Context()); ok {
		t.Fatal("subscription still open")
	}
	if q, i := e.Queue(); len(q.Entries) != 0 || i != nil || e.Snapshot().Loading {
		t.Fatal("shutdown retained playback state")
	}
}

func TestEngineSlowSubscriberAndConcurrentShutdown(t *testing.T) {
	e := NewEngine(&Controller{})
	defer e.Close()
	slow, fast := e.Subscribe(), e.Subscribe()
	defer slow.Close()
	defer fast.Close()
	for i := range maxPendingEvents + 1 {
		e.publish(Result{Event: Rewound, Snapshot: Snapshot{LoadID: i}})
		r, ok := fast.Next(t.Context())
		if !ok || r.Resync || r.Snapshot.LoadID != i {
			t.Fatal("fast subscriber lost an event")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, ok := slow.Next(ctx); ok {
		t.Fatal("canceled read consumed an event")
	}
	if r, ok := slow.Next(t.Context()); !ok || !r.Resync || r.Snapshot.LoadID != maxPendingEvents {
		t.Fatal("backlog did not coalesce to current state")
	}
	done := make(chan struct{}, 16)
	for range 16 {
		go func() {
			defer func() { done <- struct{}{} }()
			sub := e.Subscribe()
			defer sub.Close()
			for range 50 {
				e.Submit(Command{Kind: SetVolume, Volume: .5})
				e.Snapshot()
				e.Queue()
			}
			e.Close()
		}()
	}
	for range 16 {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("concurrent shutdown hung")
		}
	}
}

func TestOpenReceiptBelongsToSubmitter(t *testing.T) {
	e := NewEngine(&Controller{Factory: func(Options) LoadablePlayer { return &engineTestPlayer{} }})
	defer e.Close()
	sub := e.Subscribe()
	defer sub.Close()
	r := e.Submit(Command{Kind: Open, Path: "track.wav"})
	if r.OpenResult == nil {
		t.Fatal("missing receipt")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	event, ok := sub.Next(ctx)
	if !ok || event.Event != Loading || event.OpenResult != nil {
		t.Fatal("subscription must not consume the receipt")
	}
	expectEvent(t, sub, Accepted)
	e.Submit(Command{Kind: Open, Path: "next.wav"})
	select {
	case err, ok := <-r.OpenResult:
		if !ok || err != nil {
			t.Fatalf("lost accepted outcome: %v %v", ok, err)
		}
	case <-ctx.Done():
		t.Fatal("open did not settle")
	}
}
