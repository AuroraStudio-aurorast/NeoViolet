package playback

import (
	"context"
	"errors"
	"image"
	"math"
	"testing"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback/queue"
)

type controllerPlayer struct {
	track
	source          Source
	options         Options
	title           string
	openErr         error
	effects         EffectsSettings
	unknownDuration bool
	delayRewind     bool
	seekStarted     chan struct{}
	allowSeek       chan struct{}
}

func (p *controllerPlayer) OpenContext(_ context.Context, path string) error {
	p.source = Source{Path: path}
	return p.openErr
}

func (p *controllerPlayer) OpenReaderContext(_ context.Context, path string, data []byte) error {
	p.source = Source{Path: path, Data: data}
	return p.openErr
}

func (p *controllerPlayer) Duration() time.Duration {
	if p.unknownDuration {
		return 0
	}
	return p.track.Duration()
}
func (p *controllerPlayer) SetEffects(e EffectsSettings) error { p.effects = e; return nil }
func (p *controllerPlayer) Effects() EffectsSettings           { return p.effects }
func (*controllerPlayer) EffectsSampleRate() int               { return 48000 }
func (p *controllerPlayer) Title() string                      { return p.title }
func (*controllerPlayer) Artist() string                       { return "Artist" }
func (*controllerPlayer) Album() string                        { return "Album" }
func (*controllerPlayer) CoverImage() image.Image              { return image.Black }
func (*controllerPlayer) Path() string                         { return "decoder-cache-file.tmp" }
func (p *controllerPlayer) RewindMayBlock() bool               { return p.delayRewind }
func (p *controllerPlayer) Seek(pos time.Duration) error {
	if p.seekStarted != nil {
		close(p.seekStarted)
		<-p.allowSeek
	}
	return p.track.Seek(pos)
}

func controllerWithPlayers(t *testing.T, players ...*controllerPlayer) *Controller {
	t.Helper()
	c := &Controller{Mode: queue.Order, Factory: func(o Options) LoadablePlayer {
		p := players[0]
		players = players[1:]
		p.options = o
		return p
	}}
	t.Cleanup(c.Close)
	return c
}

func completeLoad(t *testing.T, c *Controller, r Result) Snapshot {
	t.Helper()
	if r.Err != nil || r.Event != Loading || !r.Snapshot.Loading || r.Work == nil {
		t.Fatalf("expected load, got %+v", r)
	}
	done := c.Complete(r.Work())
	if done.Err != nil || done.Event != Accepted || done.Snapshot.Loading || !done.Snapshot.HasTrack || !done.Snapshot.IsPlaying || done.Snapshot.TrackID != r.Snapshot.LoadID {
		t.Fatalf("load not accepted: %+v", done)
	}
	return done.Snapshot
}

func TestControllerSourceIdentity(t *testing.T) {
	const raw = "https://listener@example.test/path/First%20song.flac?token=test#part"
	const display = "https://example.test/path/First%20song.flac"
	first, second := new(controllerPlayer), &controllerPlayer{title: "Tagged"}
	c := controllerWithPlayers(t, first, second)
	options := Options{SoundfontPath: "before.sf2"}
	c.Submit(Command{Kind: Configure, Mode: queue.Order, Options: options})
	r := c.Submit(Command{Kind: Open, Path: raw, Position: 3 * time.Second})
	if first.source.Path != "" || r.Snapshot.HasTrack {
		t.Fatal("Submit opened media synchronously")
	}
	c.Submit(Command{Kind: Configure, Mode: queue.Order, Options: Options{SoundfontPath: "after.sf2"}})
	s := completeLoad(t, c, r)
	if s.Path != display || s.Title != "First song.flac" || s.Album != "Album" || s.Artist != "Artist" || s.Cover != image.Black || s.Elapsed != 3*time.Second || first.options != options {
		t.Fatalf("source metadata or request options lost: %+v", s)
	}
	list, intent := c.Queue()
	if intent != nil || len(list.Entries) != 1 || list.Entries[0].Track.Path != raw || list.Entries[0].Track.Format != "FLAC" || first.source.Path != raw {
		t.Fatal("display path replaced source identity")
	}
	list.Entries[0].Track.Path = "modified"
	again, _ := c.Queue()
	if again.Entries[0].Track.Path != raw {
		t.Fatal("queue reader mutated playback")
	}
	c.Input = func(context.Context) ([]byte, error) { return []byte("bytes"), nil }
	s = completeLoad(t, c, c.Submit(Command{Kind: Open, Path: "-"}))
	if s.Path != "stdin" || s.Title != "Tagged" || second.source.Path != "stdin" || string(second.source.Data) != "bytes" || first.closed != 1 {
		t.Fatal("buffered source did not retain its name, data and tags")
	}
}

func TestControllerSupersededSelections(t *testing.T) {
	stale, active := new(controllerPlayer), new(controllerPlayer)
	c := controllerWithPlayers(t, stale, active)
	items := []library.Track{{Path: "a"}, {Path: "b"}, {Path: "c"}}
	first := c.Submit(Command{Kind: Select, Tracks: items})
	items[2].Path = "changed"
	if r := c.Submit(Command{Kind: Append, Tracks: items}); r.Err == nil {
		t.Fatal("append during pending replacement succeeded")
	}
	second := c.Submit(Command{Kind: Next})
	if first.Work() != nil {
		t.Fatal("unstarted superseded work created a candidate")
	}
	msg := second.Work()
	third := c.Submit(Command{Kind: Next})
	if stale.closed != 1 || stale.source.Path != "b" || msg == nil {
		t.Fatal("superseded preparation retained ownership")
	}
	if r := c.Complete(msg); r.Event != Unchanged || !r.Snapshot.Loading || r.Snapshot.LoadID != third.Snapshot.LoadID || stale.closed != 1 {
		t.Fatal("late result changed pending load")
	}
	list, pending := c.Queue()
	if len(list.Entries) != 0 || pending == nil || pending.Track.Path != "c" {
		t.Fatal("replacement published before acceptance or borrowed caller data")
	}
	accepted := completeLoad(t, c, third)
	if accepted.Path != "c" || accepted.QueueRevision <= third.Snapshot.QueueRevision {
		t.Fatal("wrong replacement committed")
	}
	if r := c.Submit(Command{Kind: Move, Index: 2, Delta: -1}); r.Cursor != 1 {
		t.Fatal("move cursor")
	}
	c.Submit(Command{Kind: Remove, Index: 1})
	list, _ = c.Queue()
	if list.Detached != pending.Entry {
		t.Fatal("remove did not detach playback")
	}
	if r := c.Submit(Command{Kind: Undo}); r.Cursor != 1 {
		t.Fatal("undo cursor")
	}
	list, _ = c.Queue()
	if list.Current != pending.Entry || list.CurrentIndex() != 1 {
		t.Fatal("undo did not restore entry")
	}
	active.ended = true
	next := c.Submit(Command{Kind: Poll})
	if next.Event != Loading {
		t.Fatal("clean EOF did not request the ordered successor")
	}
	c.Close()
	if next.Work() != nil || active.closed != 1 || !errors.Is(c.Submit(Command{Kind: Play}).Err, ErrClosed) {
		t.Fatal("close failed to retire pending work")
	}
}

func TestControllerRejectedCommands(t *testing.T) {
	p := new(controllerPlayer)
	c := controllerWithPlayers(t, p)
	s := completeLoad(t, c, c.Submit(Command{Kind: Open, Path: "track"}))
	stale := s.TrackID - 1
	for _, cmd := range []Command{
		{}, {Kind: Open}, {Kind: Select, Index: -1}, {Kind: SetMode, Mode: "invalid"},
		{Kind: SetVolume, Volume: math.NaN()}, {Kind: SetVolume, Volume: math.Inf(1)},
		{Kind: SetEffects, Effects: EffectsSettings{Pan: 2}},
		{Kind: Pause, ExpectedTrack: &stale},
		{Kind: Configure, Mode: "invalid", Immediate: true, Options: Options{SoundfontPath: "invalid"}},
	} {
		r := c.Submit(cmd)
		if r.Err == nil || r.Work != nil || r.Snapshot.TrackID != s.TrackID || !r.Snapshot.IsPlaying || r.Snapshot.Volume != s.Volume || r.Snapshot.Mode != s.Mode || c.Immediate || c.Options != (Options{}) {
			t.Fatalf("rejected command %d mutated state: %+v", cmd.Kind, r)
		}
	}
	if r := c.Submit(Command{Kind: Seek, Position: 2 * time.Minute, ExpectedTrack: &s.TrackID}); r.Err != nil || r.Snapshot.Elapsed != time.Minute {
		t.Fatal("absolute seek did not clamp")
	}
	if r := c.Submit(Command{Kind: SeekRelative, Position: -2 * time.Minute}); r.Err != nil || r.Snapshot.Elapsed != 0 {
		t.Fatal("relative seek did not clamp")
	}
}

func TestControllerMissingSources(t *testing.T) {
	var c Controller
	defer c.Close()
	for _, path := range []string{"-", "path"} {
		load := c.Submit(Command{Kind: Open, Path: path})
		r := c.Complete(load.Work())
		if r.Event != Failed || r.Err == nil || r.Snapshot.Loading || r.Snapshot.HasTrack {
			t.Fatalf("missing source %q left request active: %+v", path, r)
		}
	}
}

func TestControllerUnknownDurationInitialSeek(t *testing.T) {
	p := &controllerPlayer{unknownDuration: true}
	c := controllerWithPlayers(t, p)
	s := completeLoad(t, c, c.Submit(Command{Kind: Open, Path: "stream", Position: time.Second}))
	if s.Elapsed != time.Second || s.Duration != 0 || p.position != time.Second {
		t.Fatal("unknown duration suppressed initial seek")
	}
}

func TestControllerFailedSwitch(t *testing.T) {
	for _, immediate := range []bool{true, false} {
		active, bad := new(controllerPlayer), &controllerPlayer{openErr: errors.New("cannot open")}
		c := controllerWithPlayers(t, active, bad)
		c.Submit(Command{Kind: Configure, Mode: queue.Order, Immediate: immediate})
		s := completeLoad(t, c, c.Submit(Command{Kind: Open, Path: "first"}))
		load := c.Submit(Command{Kind: Open, Path: "broken"})
		if r := c.Submit(Command{Kind: Pause, ExpectedTrack: &s.TrackID}); r.Err == nil {
			t.Fatal("stale transport command accepted while loading")
		}
		r := c.Complete(load.Work())
		if r.Event != Failed || !errors.Is(r.Err, bad.openErr) || bad.closed != 1 || r.Snapshot.HasTrack == immediate || r.Snapshot.Loading {
			t.Fatalf("failed switch: %+v", r)
		}
		if immediate && (active.closed != 1 || r.Snapshot.Path != "") {
			t.Fatal("immediate switch retained previous track")
		}
		if !immediate && (active.closed != 0 || !active.playing || r.Snapshot.TrackID != s.TrackID) {
			t.Fatal("failed switch displaced active track")
		}
	}
}

func startControllerRewind(t *testing.T, c *Controller, p *controllerPlayer) Result {
	t.Helper()
	c.Submit(Command{Kind: SetMode, Mode: queue.RepeatOne})
	completeLoad(t, c, c.Submit(Command{Kind: Open, Path: "repeat"}))
	p.ended, p.playing, p.position = true, false, time.Minute
	r := c.Submit(Command{Kind: Poll})
	if r.Event != Rewinding || r.Work == nil || !r.Snapshot.Rewinding || !r.Snapshot.HasTrack || p.position != time.Minute {
		t.Fatalf("rewind did not defer: %+v", r)
	}
	return r
}

func TestControllerDeferredRewind(t *testing.T) {
	p := &controllerPlayer{delayRewind: true}
	c := controllerWithPlayers(t, p)
	r := startControllerRewind(t, c, p)
	c.Submit(Command{Kind: Pause})
	c.Submit(Command{Kind: SetVolume, Volume: .42})
	preset := EffectsSettings{Pan: .5}
	c.Submit(Command{Kind: SetEffects, Effects: preset})
	done := c.Complete(r.Work())
	if done.Err != nil || done.Event != Rewound || done.Snapshot.Loading || done.Snapshot.IsPlaying || done.Snapshot.TrackID != r.Snapshot.TrackID || done.Snapshot.SeekRevision != r.Snapshot.SeekRevision+1 || done.Snapshot.Elapsed != 0 || p.volume != .42 || p.effects != preset {
		t.Fatalf("rewind lost intervening commands: %+v", done)
	}
}

func TestControllerSwitchWhileWorkerOwnsRewind(t *testing.T) {
	p := &controllerPlayer{delayRewind: true, seekStarted: make(chan struct{}), allowSeek: make(chan struct{})}
	next := new(controllerPlayer)
	c := controllerWithPlayers(t, p, next)
	rewind := startControllerRewind(t, c, p)
	done := make(chan *Completion, 1)
	go func() { done <- rewind.Work() }()
	<-p.seekStarted
	s := completeLoad(t, c, c.Submit(Command{Kind: Open, Path: "next"}))
	if p.closed != 0 {
		t.Error("closed player while worker was seeking")
	}
	close(p.allowSeek)
	if msg := <-done; msg != nil || p.closed != 1 {
		t.Fatal("canceled worker did not release its player")
	}
	if c.Snapshot().TrackID != s.TrackID || !next.playing || next.closed != 0 {
		t.Fatal("late rewind displaced new playback")
	}
}
