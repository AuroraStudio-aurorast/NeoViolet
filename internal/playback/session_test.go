package playback

import (
	"errors"
	"testing"
	"time"
)

type track struct {
	Player
	playing  bool
	startErr error
	closed   int
	volume   float64
	ended    bool
}

func (p *track) IsPlaying() bool            { return p.playing }
func (p *track) Pause()                     { p.playing = false }
func (p *track) Play() error                { p.playing = p.startErr == nil; return p.startErr }
func (p *track) Close() error               { p.closed++; return nil }
func (p *track) SetVolume(v float64)        { p.volume = v }
func (p *track) Duration() time.Duration    { return time.Minute }
func (p *track) PlaybackEnd() (bool, error) { return p.ended, nil }
func (p *track) Seek(time.Duration) error   { return nil }
func (p *track) Position() time.Duration    { return 0 }

func TestSessionReplace(t *testing.T) {
	for _, playing := range []bool{true, false} {
		current := &track{playing: playing}
		s := Session{Player: current, Volume: .4}
		failure := errors.New("start failed")
		bad := &track{startErr: failure}
		if err := s.Replace(bad, EffectsSettings{}); !errors.Is(err, failure) {
			t.Fatal(err)
		}
		if current.playing != playing || s.Player != current || bad.closed != 1 || current.closed != 0 {
			t.Fatal("failed handoff did not roll back")
		}
		next := &track{}
		if err := s.Replace(next, EffectsSettings{}); err != nil {
			t.Fatal(err)
		}
		if current.closed != 1 || s.Player != next || !next.playing || next.volume != .4 || s.Duration != time.Minute {
			t.Fatal("replacement was not committed")
		}
		s.Close()
		s.Close()
		if next.closed != 1 || s.Player != nil || s.Volume != .4 {
			t.Fatal("invalid close or lost volume")
		}
	}
}

func TestSessionEndOncePerPlayback(t *testing.T) {
	p := &track{ended: true}
	s := Session{Player: p}
	for range 2 {
		if ended, err := s.PollEnd(); !ended || err != nil {
			t.Fatal("missing EOF")
		}
		if ended, _ := s.PollEnd(); ended {
			t.Fatal("duplicate EOF")
		}
		if err := s.SeekPlayer(0); err != nil {
			t.Fatal(err)
		}
	}
}
