package upnp

import (
	"context"
	"errors"
	"image"
	"sync"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/pcm"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

// Factory creates one transport owner per application session. Candidates
// prepare independently and do not touch the selected renderer's playback.
func Factory(location string) playback.PlayerFactory {
	owner := &session{location: location}
	return func(opts playback.Options) playback.LoadablePlayer {
		return &player{owner: owner, opts: pcm.Options(opts), volume: 1}
	}
}

type session struct {
	sync.Mutex
	location            string
	volumeKnown         bool
	ceiling, lastVolume uint64
	active              *player
}

type player struct {
	owner  *session
	opts   pcm.Options
	remote *renderer
	track  *track
	volume float64
	closed bool
	cancel context.CancelFunc
	done   chan struct{}

	mu    sync.RWMutex
	state snapshot
}

type snapshot struct {
	at                 time.Time
	position, duration time.Duration
	playing, ended     bool
	err                error
}

func (p *player) OpenContext(ctx context.Context, path string) error {
	return p.open(ctx, playback.Source{Path: path})
}
func (p *player) OpenReaderContext(ctx context.Context, name string, data []byte) error {
	return p.open(ctx, playback.Source{Path: name, Data: data})
}
func (p *player) open(ctx context.Context, src playback.Source) error {
	r, err := describe(ctx, p.owner.location)
	if err != nil {
		return err
	}
	p.remote = r
	tr, err := r.prepare(ctx, src, p.opts)
	if err != nil {
		return err
	}
	p.track = tr
	p.state.duration = tr.duration
	return nil
}

func (p *player) Path() string            { return p.track.path }
func (p *player) Title() string           { return p.track.tags.Title }
func (p *player) Artist() string          { return p.track.tags.Artist }
func (p *player) Album() string           { return p.track.tags.Album }
func (p *player) CoverImage() image.Image { return p.track.tags.Artwork }
func (*player) RewindMayBlock() bool      { return true }

func (p *player) read() snapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.state
}
func (p *player) publish(st snapshot) {
	p.mu.Lock()
	p.state = st
	p.mu.Unlock()
}

func (p *player) IsPlaying() bool         { return p.read().playing }
func (p *player) Duration() time.Duration { return p.read().duration }
func (p *player) PlaybackEnd() (bool, error) {
	s := p.read()
	return s.ended, s.err
}

func (s snapshot) elapsed() time.Duration {
	pos := s.position
	if s.playing {
		pos += time.Since(s.at)
	}
	if s.duration > 0 {
		return min(pos, s.duration)
	}
	return pos
}
func (p *player) Position() time.Duration { return p.read().elapsed() }

func (p *player) fail(err error) {
	s := p.read()
	s.position = s.elapsed()
	s.playing, s.ended, s.err = false, true, err
	p.publish(s)
}

func (p *player) watch(ctx context.Context) {
	defer close(p.done)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.owner.Lock()
			if ctx.Err() != nil || p.owner.active != p {
				p.owner.Unlock()
				return
			}
			if st := p.read(); !st.ended {
				poll, cancel := context.WithTimeout(ctx, 3*time.Second)
				err := p.observe(poll)
				cancel()
				if err != nil && ctx.Err() == nil {
					p.fail(err)
				}
			}
			p.owner.Unlock()
		}
	}
}

func (p *player) Close() error {
	p.owner.Lock()
	if p.closed {
		p.owner.Unlock()
		return nil
	}
	p.closed = true
	if p.cancel != nil {
		p.cancel()
	}
	var err error
	if p.owner.active == p {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err = p.stopOwned(ctx)
		if err == nil {
			err = p.restoreVolume(ctx)
		}
		p.owner.volumeKnown = false
		cancel()
		p.owner.active = nil
	}
	p.owner.Unlock()
	if p.done != nil {
		<-p.done
	}
	if p.remote != nil {
		p.remote.client.CloseIdleConnections()
	}
	if p.track != nil {
		err = errors.Join(err, p.track.stream.Close())
	}
	return err
}
