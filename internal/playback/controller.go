package playback

import (
	"context"
	"errors"
	"image"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/media"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback/queue"
)

// Controller is the serial playback state machine. It can be driven directly
// by an owner that schedules Result.Work and returns its completion, or by Engine.
type Controller struct {
	Session
	openResult                              chan error
	Fallback                                func(failed string) string // Policy follows the failed track, even after a settings change.
	List                                    queue.Queue
	Intent                                  *queue.Intent
	Factory                                 PlayerFactory
	Backend                                 string // Name of Factory, used on the next open.
	Resolve                                 func(name, executable string) (PlayerFactory, error)
	activeBackend                           string
	loadingBackend                          backendLoad
	Input                                   Input
	Options                                 Options
	Immediate                               bool
	Mode                                    string
	Effects                                 EffectsSettings
	Pending                                 *Pending
	LoadID, TrackID                         int
	volumeRevision, queueRevision, revision uint64
	rewind                                  *Pending
	resume                                  bool
	track                                   library.Track
	cover                                   image.Image
	initialSeek                             time.Duration
	closed                                  bool
}

// Queue returns a detached copy of the queue and pending selection.
func (c *Controller) Queue() (queue.Queue, *queue.Intent) { return c.List.Snapshot(), c.Intent.Clone() }

// Snapshot projects current transport state without exposing the player.
func (c *Controller) Snapshot() Snapshot {
	s := Snapshot{VolumeRevision: c.volumeRevision, Revision: c.revision, QueueRevision: c.queueRevision, SeekRevision: c.SeekRevision(), LoadID: c.LoadID, TrackID: c.TrackID,
		NextBackend: c.Backend,
		Path:        audiourl.Redact(c.track.Path), Title: c.track.Title, Artist: c.track.Artist, Album: c.track.Album, Mode: c.Mode,
		HasTrack: c.Player != nil || c.rewind != nil, Loading: c.Pending != nil || c.rewind != nil, Rewinding: c.rewind != nil,
		Volume: c.Volume, IsPlaying: c.IsPlaying, Elapsed: c.Elapsed, Duration: c.Duration, Progress: c.Progress, Cover: c.cover, Effects: c.Effects}
	if s.HasTrack {
		s.Backend = c.activeBackend
	}
	if ctl, ok := c.Player.(EffectsController); ok {
		s.EffectsAvailable = true
		s.EffectsRate = ctl.EffectsSampleRate()
	}
	return s
}

func (c *Controller) result(event EventKind, err error) Result {
	c.revision++
	return Result{Snapshot: c.Snapshot(), Event: event, Err: err, Cursor: -1}
}

// Close cancels pending work and releases current playback.
func (c *Controller) Close() {
	if c.closed {
		return
	}
	c.closed = true
	c.cancelOpenResult()
	c.List = queue.Queue{}
	c.queueRevision++
	c.revision++
	c.Pending.Cancel()
	c.rewind.Cancel()
	c.Pending, c.rewind, c.Intent = nil, nil, nil
	c.loadingBackend = backendLoad{}
	c.Session.Close()
	c.track = library.Track{}
	c.cover = nil
}

// Submit applies a single command. It never opens media on the calling goroutine.
func (c *Controller) Submit(cmd Command) Result {
	if c.closed {
		return c.result(Unchanged, ErrClosed)
	}
	if cmd.ExpectedTrack != nil && (c.TrackID != *cmd.ExpectedTrack || c.Player == nil || c.Pending != nil) {
		return c.result(Unchanged, errors.New("requested track is no longer available"))
	}
	var err error
	cursor := -1
	switch cmd.Kind {
	case Configure, SetMode:
		if !slices.Contains(queue.Modes(), cmd.Mode) {
			return c.result(Unchanged, errors.New("invalid playback mode"))
		}
		if cmd.Kind == Configure {
			c.Options, c.Immediate = cmd.Options, cmd.Immediate
		}
		if c.Mode != cmd.Mode {
			c.Mode = cmd.Mode
			c.List.ResetShuffle(c.Intent)
			c.queueRevision++
		}
	case ValidateBackend:
		_, err = c.resolveBackend(cmd.Backend, cmd.BackendPath)
	case SwitchBackend:
		return c.switchBackend(cmd.Backend, cmd.BackendPath, cmd.NextOnly)
	case Open:
		if cmd.Path == "" {
			return c.result(Unchanged, errors.New("empty media path"))
		}
		r := c.begin(cmd.Path, nil, cmd.Position)
		c.openResult = make(chan error, 1)
		r.OpenResult = c.openResult
		return r
	case Select:
		var intent *queue.Intent
		if len(cmd.Tracks) > 0 {
			intent = c.List.Select(cmd.Tracks, cmd.Index)
		} else if cmd.Index >= 0 && cmd.Index < len(c.List.Entries) {
			intent = queue.Load(c.List.Entries[cmd.Index], nil, false)
		}
		if intent == nil {
			return c.result(Unchanged, errors.New("invalid queue entry"))
		}
		return c.begin(intent.Track.Path, intent, 0)
	case Next, Previous:
		delta := 1
		if cmd.Kind == Previous {
			delta = -1
		}
		intent, exhausted := c.List.Step(delta, c.Mode, c.Intent)
		if exhausted {
			c.queueRevision++
			return c.result(Exhausted, nil)
		}
		if intent != nil {
			return c.begin(intent.Track.Path, intent, 0)
		}
	case Append:
		for _, t := range cmd.Tracks {
			if !c.List.Append(t, c.Intent) {
				return c.result(Unchanged, errors.New("wait for the replacement queue to load"))
			}
		}
		c.queueRevision++
	case Remove, Undo, Move:
		switch cmd.Kind {
		case Remove:
			cursor = c.List.Remove(cmd.Index, c.Intent)
		case Undo:
			cursor = c.List.Undo(c.Intent)
		case Move:
			cursor = c.List.Move(cmd.Index, cmd.Delta)
		}
		if cursor >= 0 {
			c.queueRevision++
		}
	case Play, Pause, Toggle, Stop:
		switch {
		case c.rewind != nil || c.loadingBackend.recovering():
			c.resume = cmd.Kind == Play || cmd.Kind == Toggle && !c.resume
		case cmd.Kind == Stop:
			err = c.Rewind()
		default:
			err = c.SetPlaying(cmd.Kind == Play || cmd.Kind == Toggle && c.Player != nil && !c.Player.IsPlaying())
		}
	case Seek:
		pos := max(0, cmd.Position)
		if c.Duration > 0 {
			pos = min(pos, c.Duration)
		}
		err = c.SeekPlayer(pos)
	case SeekRelative:
		_, err = c.SeekBy(cmd.Position)
	case SetVolume:
		if math.IsNaN(cmd.Volume) || math.IsInf(cmd.Volume, 0) {
			return c.result(Unchanged, errors.New("invalid volume"))
		}
		c.SetVolume(cmd.Volume)
		c.volumeRevision++
	case SetEffects:
		if err = cmd.Effects.Validate(); err == nil && c.Player != nil {
			if ctl, ok := c.Player.(EffectsController); ok {
				err = ctl.SetEffects(cmd.Effects)
			} else {
				err = errors.New("effects unavailable for this playback backend")
			}
		}
		if err == nil {
			c.Effects = cmd.Effects
		}
	case Poll:
		wasPlaying := c.IsPlaying
		c.UpdatePosition()
		if c.Pending == nil && c.rewind == nil {
			if ended, problem := c.PollEnd(); ended {
				if problem != nil {
					if r, ok := c.retryBackend(backendLoad{name: c.activeBackend}, c.Player, c.track.Path, problem, true); ok {
						c.resume = wasPlaying
						return r
					}
					return c.result(PlaybackFailed, problem)
				}
				return c.advance()
			}
		}
	default:
		err = errors.New("unknown playback command")
	}
	r := c.result(Unchanged, err)
	r.Cursor = cursor
	return r
}

func (c *Controller) cancelOpenResult() {
	if c.openResult != nil {
		close(c.openResult)
		c.openResult = nil
	}
}

func (c *Controller) clearTrack() {
	c.Session.Close()
	c.track = library.Track{}
	c.cover = nil
	c.activeBackend = ""
	c.TrackID = c.LoadID
}

func (c *Controller) begin(path string, intent *queue.Intent, seek time.Duration) Result {
	c.cancelOpenResult()
	c.Pending.Cancel()
	c.LoadID++
	if c.Immediate {
		c.rewind.Cancel()
		c.rewind = nil
		c.clearTrack()
	}
	c.initialSeek = seek
	if intent != nil {
		intent.Generation = c.LoadID
	}
	c.Intent = intent
	c.queueRevision++
	return c.prepare(path, backendLoad{name: c.Backend})
}

func (c *Controller) prepare(path string, load backendLoad) Result {
	return c.prepareInput(path, load, nil)
}

func (c *Controller) prepareInput(path string, load backendLoad, cached *media.Source) Result {
	c.loadingBackend = load
	ctx, cancel := context.WithCancel(context.Background())
	pending := NewPending(nil, cancel)
	pending.input = cached
	c.Pending = pending
	options, input, id := c.Options, c.Input, c.LoadID
	event := Loading
	factory := c.Factory
	if load.retry != nil {
		factory = load.retry.factory
	}
	if load.replacement != nil {
		factory = load.replacement
		event = SwitchingBackend
	}
	r := c.result(event, nil)
	r.Work = func() *Completion {
		acquired, ok := pending.takeInput()
		if !ok {
			return nil
		}
		src := Source{Path: path}
		var err error
		if path == "-" {
			src.Path = "stdin"
			if input == nil {
				err = errors.New("stdin is unavailable")
			} else {
				src.Data, err = input(ctx)
			}
		}
		var p Player
		if err == nil {
			p, err = factory.prepare(ctx, src, options, acquired)
		}
		if !pending.Deliver(p) {
			return nil
		}
		return &Completion{Generation: id, Pending: pending, Player: p, Path: src.Path, Err: err}
	}
	return r
}

func (c *Controller) advance() Result {
	intent, rewind, exhausted := c.List.Advance(c.Mode)
	if exhausted {
		c.queueRevision++
		return c.result(Exhausted, nil)
	}
	if rewind {
		if p, ok := c.Player.(interface{ RewindMayBlock() bool }); ok && p.RewindMayBlock() {
			player := c.Player
			c.Player = nil
			c.LoadID++
			id := c.LoadID
			pending := NewPending(player, nil)
			c.rewind, c.resume = pending, true
			r := c.result(Rewinding, nil)
			r.Work = func() *Completion {
				if !pending.Claim() {
					return nil
				}
				player.Pause()
				err := player.Seek(0)
				if !pending.Deliver(player) {
					return nil
				}
				return &Completion{Player: player, Pending: pending, Rewind: true, Generation: id, Err: err}
			}
			return r
		}
		if err := c.Rewind(); err == nil {
			if err := c.SetPlaying(true); err != nil {
				return c.result(PlaybackFailed, err)
			}
			return c.result(Rewound, nil)
		}
		intent = queue.Load(c.List.Entries[c.List.CurrentIndex()], nil, false)
	}
	if intent == nil {
		return c.result(Ended, nil)
	}
	return c.begin(intent.Track.Path, intent, 0)
}

// Complete accepts only work that still belongs to this session.
func (c *Controller) Complete(msg *Completion) Result {
	if msg == nil {
		return c.result(Unchanged, nil)
	}
	if c.closed {
		msg.Discard()
		return c.result(Unchanged, ErrClosed)
	}
	if msg.Rewind {
		if msg.Pending == nil || c.rewind != msg.Pending || !msg.Pending.Claim() {
			msg.Discard()
			return c.result(Unchanged, nil)
		}
		c.rewind = nil
		err := msg.Err
		if err == nil {
			if ctl, ok := msg.Player.(EffectsController); ok {
				err = ctl.SetEffects(c.Effects)
			}
		}
		return c.result(Rewound, c.FinishRewind(msg.Player, c.resume, err))
	}
	if msg.Generation != c.LoadID || msg.Pending != nil && msg.Pending != c.Pending {
		msg.Discard()
		return c.result(Unchanged, nil)
	}
	if msg.Player != nil && msg.Pending != nil && !msg.Pending.Claim() {
		return c.result(Unchanged, nil)
	}
	c.Pending.Cancel()
	c.Pending = nil
	load := c.loadingBackend
	c.loadingBackend = backendLoad{}
	err := msg.Err
	if err == nil {
		if msg.Player == nil {
			err = errors.New("missing prepared player")
		} else {
			err = c.replace(msg.Player, c.Effects, load.replacement != nil, load.recovering() && c.resume)
		}
	}
	if err != nil {
		if msg.Player != nil {
			defer func() { _ = msg.Player.Close() }()
		}
		if r, ok := c.retryBackend(load, msg.Player, msg.Path, err, false); ok {
			return r
		}
		err = load.failure(err)
	}
	if load.recovering() && err != nil {
		// Both transports are unusable. Keep the queue cursor for manual
		// navigation, but do not expose a dead player as an active track.
		c.clearTrack()
	}
	if load.replacement != nil {
		return load.outcome(c.finishBackendSwitch(load, err))
	}
	intent := c.Intent
	c.Intent = nil
	c.queueRevision++
	// Settle before accepting another command, even if event delivery lags.
	// An optional seek failure does not undo successful playback.
	if c.openResult != nil {
		c.openResult <- err
		c.cancelOpenResult()
	}
	if err != nil {
		c.List.Fail(intent, c.Immediate)
		return c.result(Failed, err)
	}
	c.rewind.Cancel()
	c.rewind = nil
	c.TrackID = c.LoadID
	c.activeBackend = load.name
	c.track = trackInfo(msg.Path, msg.Player)
	c.cover = msg.Player.CoverImage()
	c.List.Accept(intent, c.track, c.Mode)
	if c.initialSeek > 0 {
		pos := c.initialSeek
		if c.Duration > 0 {
			pos = min(pos, c.Duration)
		}
		err = c.SeekPlayer(pos)
	}
	return load.outcome(c.result(Accepted, err))
}

func trackInfo(path string, p Player) library.Track {
	display := audiourl.Redact(path)
	if u, ok := audiourl.Parse(path); ok {
		display = u.Path
	}
	title := p.Title()
	if title == "" {
		title = filepath.Base(display)
	}
	return library.Track{Path: path, Title: title, Artist: p.Artist(), Album: p.Album(), Duration: p.Duration(), Format: strings.ToUpper(strings.TrimPrefix(filepath.Ext(display), "."))}
}

// ErrClosed signals a request made after shutdown.
var ErrClosed = errors.New("playback engine closed")
