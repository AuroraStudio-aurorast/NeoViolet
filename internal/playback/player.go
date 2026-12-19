// Package playback owns playback contracts and track transitions independently
// of the terminal, GUI protocol, and concrete audio output.
package playback

import (
	"context"
	"errors"
	"image"
	"time"
)

// Player controls one prepared track. PlaybackEnd distinguishes a natural
// end from pause, stop, and playback failure even without a known duration.
type Player interface {
	Play() error
	Pause()
	Seek(time.Duration) error
	SetVolume(float64)
	IsPlaying() bool
	PlaybackEnd() (bool, error)
	Duration() time.Duration
	Position() time.Duration
	Close() error
	Path() string
	Title() string
	Artist() string
	Album() string
	CoverImage() image.Image
}

// LoadablePlayer is visible only while a factory prepares a fresh player.
type LoadablePlayer interface {
	Player
	OpenContext(context.Context, string) error
	OpenReaderContext(context.Context, string, []byte) error
}

// Options is a snapshot of synthesis preferences for one load.
type Options struct {
	SoundfontPath  string
	TrackerBackend string
}

// PlayerFactory creates an independently closable player per request.
type PlayerFactory func(Options) LoadablePlayer

// Source names a local path or URL. Non-nil Data supplies buffered contents
// instead, with Path retained as the original display name.
type Source struct {
	Path string
	Data []byte
}

// Prepare returns a paused player. Only success transfers ownership to the caller.
func (f PlayerFactory) Prepare(ctx context.Context, source Source, opts Options) (Player, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if f == nil {
		return nil, errors.New("missing player factory")
	}
	p := f(opts)
	if p == nil {
		return nil, errors.New("factory returned no player")
	}
	var err error
	if source.Data != nil {
		err = p.OpenReaderContext(ctx, source.Path, source.Data)
	} else {
		err = p.OpenContext(ctx, source.Path)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	return p, nil
}
