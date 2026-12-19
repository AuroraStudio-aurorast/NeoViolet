// Package playback owns playback contracts and track transitions independently
// of the terminal, GUI protocol, and concrete audio output.
package playback

import (
	"context"
	"errors"
	"image"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/media"
)

// ErrBackendUnavailable indicates a failed transport, not a media error.
var ErrBackendUnavailable = errors.New("playback backend unavailable")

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
	p, err := f.prepare(ctx, source, opts, nil)
	if err != nil && p != nil {
		_ = p.Close()
		return nil, err
	}
	return p, err
}

// The controller may recover the input from a failed player before closing it.
func (f PlayerFactory) prepare(ctx context.Context, source Source, opts Options, input *media.Source) (Player, error) {
	if input != nil {
		defer func() {
			if input != nil {
				_ = input.Close()
			}
		}()
	}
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
	switch {
	case input != nil:
		target, ok := p.(interface {
			OpenMedia(context.Context, *media.Source) error
		})
		if !ok {
			_ = p.Close()
			return nil, errors.New("backend cannot reuse acquired media")
		}
		err = target.OpenMedia(ctx, input)
		input = nil
	case source.Data != nil:
		err = p.OpenReaderContext(ctx, source.Path, source.Data)
	default:
		err = p.OpenContext(ctx, source.Path)
	}
	if err == nil {
		err = ctx.Err()
	}
	if errors.Is(err, ErrBackendUnavailable) && ctx.Err() == nil {
		return p, err
	}
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	return p, nil
}
