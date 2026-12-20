package playback

import (
	"context"
	"image"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback/queue"
)

// Kind identifies an operation, independent of how it was requested.
type Kind uint8

// Playback operations.
const (
	Open Kind = iota + 1
	Play
	Pause
	Toggle
	Stop
	SetVolume
	Seek
	SeekRelative
	Next
	Previous
	SetMode
	SetEffects
	Select
	Append
	Remove
	Undo
	Move
	Configure
	Poll
	SwitchBackend
	ValidateBackend
)

// Command describes one requested action. Tracks is borrowed only until submission returns.
type Command struct {
	Kind          Kind
	Backend       string
	BackendPath   string // Optional executable for validation or backend selection.
	NextOnly      bool   // SwitchBackend changes only future opens.
	Path          string
	Tracks        []library.Track
	Index, Delta  int
	Position      time.Duration
	Volume        float64
	Mode          string
	Effects       EffectsSettings
	Options       Options
	Immediate     bool
	ExpectedTrack *int
}

// Snapshot contains presentation-safe data. Queue contents have a separate
// revision so clock updates never copy the library or expose the player.
type Snapshot struct {
	Revision, QueueRevision, SeekRevision, VolumeRevision uint64
	LoadID, TrackID                                       int
	Path, Title, Artist, Album, Mode                      string
	Backend, NextBackend                                  string // Active track and selected factory, respectively.
	HasTrack, Loading, IsPlaying, Rewinding               bool
	Volume, Progress                                      float64
	Duration, Elapsed                                     time.Duration
	Cover                                                 image.Image
	Effects                                               EffectsSettings
	EffectsAvailable                                      bool
	EffectsRate                                           int
}

// EventKind identifies a discrete transition. Progress is sampled via Snapshot.
type EventKind uint8

// Playback transitions.
const (
	Unchanged EventKind = iota
	Loading
	Accepted
	Failed
	Rewinding
	Rewound
	Ended
	Exhausted
	PlaybackFailed
	Canceled
	SwitchingBackend
	BackendSwitched
	BackendSwitchFailed
)

// Result includes any work for an external scheduler. Engine runs that work itself.
type Result struct {
	FallbackFrom string // Original backend when automatic recovery was attempted.
	// OpenResult is the submitter's one-shot receipt for Open. A nil error
	// means the track started. Cancellation closes it without sending.
	OpenResult <-chan error
	// Resync indicates that this subscriber fell behind and should rebuild
	// presentation from Snapshot before processing subsequent transitions.
	Resync   bool
	Event    EventKind
	Snapshot Snapshot
	Err      error
	Cursor   int
	Work     func() *Completion
}

// Completion is a single-use worker result. The owner must accept or discard it.
type Completion struct {
	Player     Player
	Generation int
	Path       string
	Err        error
	Pending    *Pending
	Rewind     bool
}

// Discard releases a result even if its consumer has stopped.
func (c *Completion) Discard() {
	if c.Pending != nil {
		c.Pending.Cancel()
	} else if c.Player != nil {
		_ = c.Player.Close()
	}
}

// Input reads buffered input on demand. Only the application knows about stdin.
type Input func(context.Context) ([]byte, error)

// Driver is the command boundary used by the host and its adapters.
type Driver interface {
	Submit(Command) Result
	Snapshot() Snapshot
	Queue() (queue.Queue, *queue.Intent)
	Close()
}
