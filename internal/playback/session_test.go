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
	seekErr  error
	position time.Duration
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
func (p *track) Seek(pos time.Duration) error {
	if p.seekErr != nil {
		return p.seekErr
	}
	p.position = pos
	return nil
}
func (p *track) Position() time.Duration { return p.position }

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

func TestSessionClockAndSeek(t *testing.T) {
	var s Session
	s.UpdatePosition()
	if err := s.SeekPlayer(time.Second); err != nil {
		t.Fatal(err)
	}
	p := &track{}
	s.Player = p
	for _, tc := range []struct {
		pos      time.Duration
		progress float64
	}{
		{-time.Second, 0}, {15 * time.Second, .25}, {90 * time.Second, 1},
	} {
		p.position = tc.pos
		s.UpdatePosition()
		if s.Elapsed != tc.pos || s.Progress != tc.progress {
			t.Errorf("at %v: elapsed=%v progress=%v", tc.pos, s.Elapsed, s.Progress)
		}
	}
	for _, playing := range []bool{false, true} {
		p.playing = playing
		s.IsPlaying = !playing
		rev := s.SeekRevision()
		if err := s.SeekPlayer(30 * time.Second); err != nil {
			t.Fatal(err)
		}
		if p.position != 30*time.Second || s.IsPlaying != playing || s.SeekRevision() != rev+1 {
			t.Fatal("seek did not publish the new position and playback state")
		}
	}
	p.playing = false
	p.seekErr = errors.New("seek failed")
	rev := s.SeekRevision()
	if _, err := s.SeekBy(time.Second); !errors.Is(err, p.seekErr) || s.IsPlaying || s.SeekRevision() != rev {
		t.Fatal("failed seek changed the revision or retained stale playback state")
	}
}

func TestSessionControlsWithoutUI(t *testing.T) {
	var s Session
	s.SetVolume(.5)
	s.AdjustVolume(.3)
	if s.Volume != .8 {
		t.Fatalf("volume before playback = %v", s.Volume)
	}
	s.SetVolume(.2)
	if s.Volume != .2 {
		t.Fatalf("absolute volume before playback = %v", s.Volume)
	}
	p := &track{position: 10 * time.Second}
	if err := s.Replace(p, EffectsSettings{}); err != nil {
		t.Fatal(err)
	}
	if p.volume != .2 {
		t.Fatalf("volume on replacement = %v", p.volume)
	}
	for _, tc := range []struct{ delta, want time.Duration }{
		{30 * time.Second, 40 * time.Second}, {-50 * time.Second, 0}, {70 * time.Second, time.Minute},
	} {
		if got, err := s.SeekBy(tc.delta); err != nil || got != tc.want || p.position != tc.want {
			t.Fatalf("relative seek %v: %v %v", tc.delta, got, err)
		}
	}
	if err := s.Rewind(); err != nil || s.IsPlaying || s.Elapsed != 0 {
		t.Fatalf("rewind failed: %v", err)
	}
	if err := s.SetPlaying(true); err != nil || !s.IsPlaying {
		t.Fatal("resume failed")
	}
	if err := s.SetPlaying(false); err != nil || s.IsPlaying {
		t.Fatal("pause failed")
	}
	s.Close()
}
