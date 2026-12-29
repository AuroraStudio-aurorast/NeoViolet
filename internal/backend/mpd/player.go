// Package mpd controls a dedicated MPD queue on behalf of the playback engine.
package mpd

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/mpd/delivery"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/mpd/wire"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

// Factory shares ownership of one partition across successive prepared players.
// Opening a candidate never modifies the daemon's queue.
func Factory(cfg config.MPDConfig, password string) playback.PlayerFactory {
	s := &session{cfg: cfg, password: password}
	return func(opts playback.Options) playback.LoadablePlayer {
		return &player{s: s, opts: opts, volume: "100"}
	}
}

type session struct {
	sync.Mutex
	cfg                                        config.MPDConfig
	password                                   string
	active                                     *player
	originalSingle, originalVolume, lastVolume string
}

type player struct {
	s               *session
	opts            playback.Options
	path            string
	track           *delivery.Track
	client          *wire.Client
	id, uri, volume string
	verifiedVersion string
	closed          bool
	cancel          context.CancelFunc
	done            chan struct{}

	// Engine snapshots must never wait for network I/O.
	mu    sync.RWMutex
	state snapshot
}

type snapshot struct {
	at                time.Time
	elapsed, duration time.Duration
	playing, ended    bool
	err               error
}

func (p *player) OpenContext(ctx context.Context, path string) error {
	return p.open(ctx, playback.Source{Path: path})
}

func (p *player) OpenReaderContext(ctx context.Context, path string, data []byte) error {
	return p.open(ctx, playback.Source{Path: path, Data: data})
}

func (p *player) dial(ctx context.Context) error {
	s := p.s
	c, err := wire.Dial(ctx, s.cfg.Address, s.password, s.cfg.Partition)
	if err != nil {
		return fmt.Errorf("connect to MPD: %w", err)
	}
	p.verifiedVersion = ""
	p.client = c
	return nil
}

func (p *player) open(ctx context.Context, src playback.Source) error {
	cfg := p.s.cfg
	if err := cfg.Validate(); err != nil {
		return err
	}
	if err := p.dial(ctx); err != nil {
		return err
	}
	cmds, err := p.client.Commands(ctx)
	if err != nil {
		return err
	}
	for _, cmd := range []string{"status", "playlistid", "addid", "deleteid", "playid", "pause", "seekid", "single", "stop"} {
		if !cmds[cmd] {
			return fmt.Errorf("MPD command unavailable: %s", cmd)
		}
	}
	p.path = audiourl.Redact(src.Path)
	p.track, err = delivery.Prepare(ctx, src, p.opts, cfg.Address, cfg.MusicDir)
	return err
}

func (p *player) Path() string            { return p.path }
func (p *player) Title() string           { return p.track.Title }
func (p *player) Artist() string          { return p.track.Artist }
func (p *player) Album() string           { return p.track.Album }
func (p *player) CoverImage() image.Image { return p.track.Cover }

func (p *player) read() snapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.state
}

func (p *player) IsPlaying() bool            { return p.read().playing }
func (p *player) Duration() time.Duration    { return p.read().duration }
func (p *player) PlaybackEnd() (bool, error) { st := p.read(); return st.ended, st.err }
func (p *player) Position() time.Duration {
	st := p.read()
	pos := st.elapsed
	if st.playing {
		pos += time.Since(st.at)
	}
	if st.duration > 0 {
		return min(pos, st.duration)
	}
	return pos
}

func seconds(v string) time.Duration {
	n, err := strconv.ParseFloat(v, 64)
	if err != nil || !(n > 0 && n < float64(math.MaxInt64)/float64(time.Second)) {
		return 0
	}
	return time.Duration(n * float64(time.Second))
}

func (p *player) update(status map[string]string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	st := &p.state
	st.playing = false
	st.err = err
	st.ended = err != nil
	if err != nil {
		return
	}
	if d := seconds(status["duration"]); d > 0 {
		st.duration = d
	}
	if status["state"] == "stop" {
		// MPD retains the current song ID on explicit stop, but releases it at EOF.
		if status["songid"] == "" {
			st.ended = true
			st.elapsed = st.duration
		} else {
			st.elapsed = 0
		}
		return
	}
	st.playing = status["state"] == "play"
	st.elapsed = seconds(status["elapsed"])
	st.at = time.Now()
}

func (p *player) watch(ctx context.Context) {
	defer close(p.done)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.s.Lock()
			if ctx.Err() != nil || p.s.active != p {
				p.s.Unlock()
				return
			}
			if p.read().err == nil {
				st, err := p.check(ctx)
				p.update(st, err)
			}
			p.s.Unlock()
		}
	}
}

func (p *player) monitor() {
	if p.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.done = make(chan struct{})
	go p.watch(ctx)
}

func (p *player) Close() error {
	p.s.Lock()
	if p.closed {
		p.s.Unlock()
		return nil
	}
	p.closed = true
	if p.cancel != nil {
		p.cancel()
	}
	var err error
	if p.s.active == p {
		err = p.remove()
		p.s.active = nil
	}
	if p.client != nil {
		err = errors.Join(err, p.client.Close())
	}
	p.s.Unlock()
	if p.done != nil {
		<-p.done
	}
	if p.track != nil {
		err = errors.Join(err, p.track.Close())
	}
	return err
}
