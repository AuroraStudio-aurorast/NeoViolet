package mpd

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/mpd/wire"
)

var errBusy = errors.New("MPD requires a dedicated empty queue with repeat, random and consume off; check the selected partition")

// Only retry reads. A lost reply never proves that a mutation failed.
func (p *player) status(ctx context.Context) (map[string]string, error) {
	st, err := p.client.Do(ctx, "status")
	if err == nil || wire.IsACK(err) || ctx.Err() != nil {
		return st, err
	}
	_ = p.client.Close()
	if err = p.dial(ctx); err != nil {
		return nil, err
	}
	return p.client.Do(ctx, "status")
}

func (p *player) exec(cmd string, args ...string) error {
	_, err := p.client.Do(context.Background(), cmd, args...)
	return err
}

func (p *player) verify(ctx context.Context) error {
	row, err := p.client.Do(ctx, "playlistid", p.id)
	if err != nil {
		return err
	}
	if p.id == "" || row["Id"] != p.id || row["file"] != p.uri {
		return errBusy
	}
	return nil
}

func compatible(st map[string]string) bool {
	return st["repeat"] == "0" && st["random"] == "0" && st["consume"] == "0" && (st["single"] == "0" || st["single"] == "1")
}

func (p *player) check(ctx context.Context) (map[string]string, error) {
	st, err := p.owned(ctx)
	if err == nil && st["error"] != "" {
		return nil, fmt.Errorf("MPD playback: %s", st["error"])
	}
	return st, err
}

func (p *player) owned(ctx context.Context) (map[string]string, error) {
	if p.closed || p.s.active != p {
		return nil, errors.New("MPD track is inactive")
	}
	st, err := p.status(ctx)
	if err != nil {
		return nil, err
	}
	if !compatible(st) || st["single"] != "1" || st["playlistlength"] != "1" || (st["songid"] != p.id && (st["songid"] != "" || st["state"] != "stop")) {
		return nil, errBusy
	}
	// A reconnect invalidates the version even if a restarted daemon
	// happens to reuse both the song ID and playlist counter.
	if version := st["playlist"]; version == "" || version != p.verifiedVersion {
		if err = p.verify(ctx); err != nil {
			return nil, err
		}
		p.verifiedVersion = version
	}
	return st, nil
}

func (p *player) Play() error {
	p.s.Lock()
	defer p.s.Unlock()
	if p.closed || p.track == nil {
		return errors.New("MPD track is not open")
	}
	if p.id == "" {
		return p.start()
	}
	st, err := p.owned(context.Background())
	if err != nil {
		return err
	}
	switch st["state"] {
	case "play":
		p.update(st, nil)
		return nil
	case "pause":
		err = p.exec("pause", "0")
	default:
		err = p.exec("playid", p.id)
	}
	if err != nil {
		return err
	}
	return p.refresh()
}

func (p *player) refresh() error {
	st, err := p.check(context.Background())
	p.update(st, err)
	return err
}

func (p *player) Pause() {
	p.s.Lock()
	defer p.s.Unlock()
	st, err := p.check(context.Background())
	if err == nil && st["state"] == "play" {
		if err = p.exec("pause", "1"); err == nil {
			_ = p.refresh()
			return
		}
	}
	p.update(st, err)
}

func (p *player) Seek(pos time.Duration) error {
	p.s.Lock()
	defer p.s.Unlock()
	st, err := p.check(context.Background())
	if err != nil {
		return err
	}
	pos = max(0, pos)
	if d := p.Duration(); d > 0 {
		pos = min(pos, d)
	}
	if err = p.exec("seekid", p.id, stamp(pos)); err != nil {
		return err
	}
	if st["state"] == "stop" {
		if err = p.exec("pause", "1"); err != nil {
			return err
		}
	}
	return p.refresh()
}

func stamp(pos time.Duration) string { return strconv.FormatFloat(pos.Seconds(), 'f', 3, 64) }

func (p *player) SetVolume(v float64) {
	p.s.Lock()
	defer p.s.Unlock()
	if math.IsNaN(v) {
		return
	}
	p.volume = strconv.Itoa(int(math.Round(min(1, max(0, v)) * 100)))
	if p.s.active != p {
		return
	}
	st, err := p.check(context.Background())
	if err == nil {
		err = p.volumeTo(st)
	}
	if err != nil {
		p.update(nil, err)
	}
}

func (p *player) volumeTo(st map[string]string) error {
	if st["volume"] == "" || st["volume"] == "-1" || st["volume"] == p.volume {
		return nil
	}
	if err := p.exec("setvol", p.volume); err != nil {
		return err
	}
	p.s.lastVolume = p.volume
	return nil
}

// RewindMayBlock lets the engine perform a repeat-one network seek in its worker.
func (*player) RewindMayBlock() bool { return true }
