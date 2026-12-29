package mpd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

func (p *player) ready() (map[string]string, error) {
	ctx := context.Background()
	if old := p.s.active; old != nil {
		return old.owned(ctx)
	}
	st, err := p.status(ctx)
	if err != nil {
		return nil, err
	}
	if !compatible(st) || st["playlistlength"] != "0" || st["state"] != "stop" {
		return nil, errBusy
	}
	p.s.originalSingle = st["single"]
	p.s.originalVolume = st["volume"]
	p.s.lastVolume = ""
	return st, nil
}

// Session.Replace pauses the old track first. Keep its queue entry until
// MPD has opened the replacement, so a decoder failure can be rolled back.
func (p *player) start() (err error) {
	st, err := p.ready()
	if err != nil {
		return err
	}
	old := p.s.active
	row, err := p.client.Do(context.Background(), "addid", p.track.URI)
	if err != nil {
		return err
	}
	p.id = row["Id"]
	if p.id == "" {
		return errors.New("MPD addid returned no song ID")
	}
	entry, err := p.client.Do(context.Background(), "playlistid", p.id)
	if err != nil {
		return err
	}
	// Unix socket clients may pass absolute paths which MPD canonicalizes.
	p.uri = entry["file"]
	if entry["Id"] != p.id || p.uri == "" || (!strings.HasPrefix(p.track.URI, "/") && p.uri != p.track.URI) {
		return errBusy
	}
	started := false
	defer func() {
		if err == nil {
			return
		}
		err = errors.Join(err, p.remove())
		if started && old != nil && st["state"] == "pause" {
			err = errors.Join(err, old.restore(st["elapsed"]))
		}
	}()
	current, err := p.status(context.Background())
	if err != nil {
		return err
	}
	want := "1"
	if old != nil {
		want = "2"
	}
	if current["playlistlength"] != want || current["songid"] != st["songid"] || !compatible(current) {
		return errBusy
	}
	if st["single"] == "0" {
		if err = p.exec("single", "1"); err != nil {
			return err
		}
	}
	if err = p.volumeTo(st); err != nil {
		return err
	}
	started = true
	if err = p.exec("playid", p.id); err != nil {
		return err
	}
	current, err = p.waitForAudio()
	if err != nil {
		return err
	}
	if old != nil {
		if err = old.remove(); err != nil {
			return err
		}
	}
	p.s.active = p
	p.update(current, nil)
	p.monitor()
	return nil
}

func (p *player) waitForAudio() (map[string]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for {
		st, err := p.status(ctx)
		if err != nil {
			return nil, err
		}
		if st["error"] != "" {
			return nil, fmt.Errorf("MPD playback: %s", st["error"])
		}
		if st["state"] == "play" && st["songid"] == p.id && st["audio"] != "" {
			return st, nil
		}
		if st["state"] == "stop" || st["songid"] != p.id {
			return nil, errors.New("MPD did not start the requested track")
		}
		select {
		case <-ctx.Done():
			return nil, errors.New("MPD timed out opening audio")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func (p *player) restore(elapsed string) error {
	ctx := context.Background()
	st, err := p.status(ctx)
	if err != nil {
		return err
	}
	if st["playlistlength"] != "1" || st["single"] != "1" {
		return errBusy
	}
	if err = p.verify(ctx); err != nil {
		return err
	}
	if err = p.exec("playid", p.id); err != nil {
		return err
	}
	if err = p.exec("pause", "1"); err != nil {
		return err
	}
	if elapsed != "" {
		return p.exec("seekid", p.id, elapsed)
	}
	return nil
}

// Never clear the queue or stop another client's song. Restore settings
// only if our last entry was removed and nobody else changed the value.
func (p *player) remove() error {
	ctx := context.Background()
	st, err := p.status(ctx)
	if err != nil {
		return err
	}
	if err = p.verify(ctx); err != nil {
		return err
	}
	if st["songid"] == p.id && st["state"] != "stop" {
		if err = p.exec("stop"); err != nil {
			return err
		}
	}
	if err = p.exec("deleteid", p.id); err != nil {
		return err
	}
	if st["playlistlength"] != "1" {
		return nil
	}
	st, err = p.status(ctx)
	if err != nil || st["playlistlength"] != "0" {
		return err
	}
	if st["single"] == "1" && p.s.originalSingle == "0" {
		err = p.exec("single", "0")
	}
	if v := p.s.originalVolume; v != "" && v != "-1" && p.s.lastVolume != "" && st["volume"] == p.s.lastVolume {
		err = errors.Join(err, p.exec("setvol", v))
	}
	return err
}
