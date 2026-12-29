package upnp

import (
	"context"
	"errors"
	"math"
	"strconv"
	"time"
)

func (r *renderer) command(ctx context.Context, action string, args ...string) error {
	_, err := r.call(ctx, r.transport, action, args...)
	return err
}

func (p *player) setURI(ctx context.Context) error {
	return p.remote.command(ctx, "SetAVTransportURI", "CurrentURI", p.track.stream.URL, "CurrentURIMetaData", p.track.didl)
}

func (p *player) stopOwned(ctx context.Context) error {
	state, err := p.remote.state(ctx)
	if err != nil || state == "STOPPED" || state == "NO_MEDIA_PRESENT" {
		return err
	}
	if err = p.owned(ctx); err != nil {
		return err
	}
	return p.remote.command(ctx, "Stop")
}

// The previous stream remains open until Session.Replace accepts its successor.
// Never displace an unrelated playing or paused track.
func (p *player) Play() error {
	p.owner.Lock()
	defer p.owner.Unlock()
	if p.closed || p.track == nil {
		return errors.New("UPnP track is not open")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	old := p.owner.active
	if old == p {
		if err := p.ensureCurrent(ctx); err != nil {
			return err
		}
		return p.resume(ctx)
	}
	if p.done != nil {
		return errOwnership
	}
	state, err := p.remote.state(ctx)
	if err != nil {
		return err
	}
	if old == nil {
		if state != "STOPPED" && state != "NO_MEDIA_PRESENT" {
			return errOwnership
		}
	} else if state != "NO_MEDIA_PRESENT" {
		if state == "STOPPED" && old.read().ended {
			if _, err = old.released(ctx); err != nil {
				return err
			}
		} else if err = old.owned(ctx); err != nil {
			return err
		}
		if state != "STOPPED" {
			if err = old.remote.command(ctx, "Stop"); err != nil {
				return err
			}
		}
	}
	if err = p.setURI(ctx); err == nil {
		err = p.verifyURI(ctx)
	}
	if err == nil {
		err = p.applyVolume(ctx)
	}
	if err == nil {
		err = p.resume(ctx)
	}
	if err != nil {
		return errors.Join(err, p.rollback(old))
	}
	p.owner.active = p
	watch, cancelWatch := context.WithCancel(context.Background())
	p.cancel = cancelWatch
	p.done = make(chan struct{})
	go p.watch(watch)
	return nil
}

// Some renderers release their URI at EOF while remaining STOPPED.
// Do not claim a different URI merely because our last track ended.
func (p *player) released(ctx context.Context) (bool, error) {
	fields, err := p.remote.call(ctx, p.remote.transport, "GetMediaInfo")
	if err != nil {
		return false, err
	}
	if fields["CurrentURI"] == "" {
		return true, nil
	}
	if fields["CurrentURI"] != p.track.stream.URL {
		return false, errOwnership
	}
	return false, nil
}

func (p *player) ensureCurrent(ctx context.Context) error {
	state, err := p.remote.state(ctx)
	if err != nil {
		return err
	}
	if p.owner.active != p {
		return errOwnership
	}
	if state == "NO_MEDIA_PRESENT" || state == "STOPPED" && p.read().ended {
		free, err := p.released(ctx)
		if err != nil || !free {
			return err
		}
		if err = p.setURI(ctx); err != nil {
			return err
		}
	}
	return p.owned(ctx)
}

func (p *player) resume(ctx context.Context) error {
	if err := p.remote.command(ctx, "Play", "Speed", "1"); err != nil {
		return err
	}
	for {
		state, err := p.remote.state(ctx)
		if err != nil {
			return err
		}
		if state == "PLAYING" {
			if err = p.observe(ctx); err != nil {
				return err
			}
			if !p.IsPlaying() {
				return errors.New("UPnP failed to start playback")
			}
			return nil
		}
		if state != "TRANSITIONING" && state != "STOPPED" {
			return errors.New("UPnP renderer declined playback")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (p *player) rollback(old *player) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	fields, err := p.remote.call(ctx, p.remote.transport, "GetMediaInfo")
	if err != nil {
		return err
	}
	uri := fields["CurrentURI"]
	if uri == p.track.stream.URL {
		if err = p.remote.command(ctx, "Stop"); err != nil {
			return err
		}
	} else if old == nil || uri != old.track.stream.URL {
		return errOwnership
	}
	if old == nil {
		return p.restoreVolume(ctx)
	}
	if uri != old.track.stream.URL {
		if err = old.setURI(ctx); err != nil {
			return err
		}
		if err = old.verifyURI(ctx); err != nil {
			return err
		}
	}
	if pos := old.Position(); pos > 0 && !old.read().ended {
		return old.remote.command(ctx, "Seek", "Unit", "REL_TIME", "Target", timestamp(pos))
	}
	return nil
}

func (p *player) Pause() {
	p.owner.Lock()
	defer p.owner.Unlock()
	if p.closed || !p.IsPlaying() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := p.owned(ctx)
	if err == nil {
		err = p.remote.command(ctx, "Pause")
	}
	if err != nil {
		p.fail(err)
		return
	}
	st := p.read()
	st.position = st.elapsed()
	st.playing = false
	p.publish(st)
}

func (p *player) Seek(pos time.Duration) error {
	p.owner.Lock()
	defer p.owner.Unlock()
	if p.closed || p.owner.active != p {
		return errOwnership
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := p.ensureCurrent(ctx); err != nil {
		return err
	}
	st := p.read()
	pos = max(0, pos)
	if st.duration > 0 {
		pos = min(pos, st.duration)
	}
	if !st.ended || pos != 0 {
		if err := p.remote.command(ctx, "Seek", "Unit", "REL_TIME", "Target", timestamp(pos)); err != nil {
			return err
		}
	}
	st.position, st.at = pos.Truncate(time.Second), time.Now()
	st.ended, st.err = false, nil
	p.publish(st)
	return nil
}

// Treat the receiver's initial level as the maximum for this session. A
// default application volume of 100% must never turn up a remote amplifier.
func (p *player) SetVolume(value float64) {
	if math.IsNaN(value) {
		return
	}
	p.owner.Lock()
	defer p.owner.Unlock()
	p.volume = min(1, max(0, value))
	if p.closed || p.owner.active != p {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := p.owned(ctx)
	if err == nil {
		err = p.applyVolume(ctx)
	}
	if err != nil {
		p.fail(err)
	}
}

// Restore only after a confirmed stop, if nobody changed the volume or URI.
func (p *player) restoreVolume(ctx context.Context) error {
	s := p.owner
	if !s.volumeKnown || s.lastVolume == s.ceiling {
		return nil
	}
	state, err := p.remote.state(ctx)
	if err != nil || state != "STOPPED" {
		return err
	}
	if err = p.verifyURI(ctx); err != nil {
		return err
	}
	current, err := p.remote.level(ctx)
	if err != nil || current != s.lastVolume {
		return err
	}
	return p.remote.setLevel(ctx, s.ceiling)
}

func (r *renderer) level(ctx context.Context) (uint64, error) {
	fields, err := r.call(ctx, r.volume, "GetVolume", "Channel", "Master")
	if err != nil {
		return 0, err
	}
	current, err := strconv.ParseUint(fields["CurrentVolume"], 10, 16)
	if err != nil {
		return 0, errors.New("invalid renderer volume")
	}
	return current, nil
}

func (r *renderer) setLevel(ctx context.Context, target uint64) error {
	_, err := r.call(ctx, r.volume, "SetVolume", "Channel", "Master", "DesiredVolume", strconv.FormatUint(target, 10))
	return err
}

func (p *player) applyVolume(ctx context.Context) error {
	r := p.remote
	if r.volume.URL == "" {
		return nil
	}
	current, err := r.level(ctx)
	if err != nil {
		return err
	}
	s := p.owner
	if !s.volumeKnown || s.lastVolume != current {
		s.ceiling = current
		s.volumeKnown = true
	}
	target := uint64(math.Round(float64(s.ceiling) * p.volume))
	if target != current {
		if err = r.setLevel(ctx, target); err != nil {
			return err
		}
	}
	s.lastVolume = target
	return nil
}
