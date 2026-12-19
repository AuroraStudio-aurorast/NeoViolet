package app

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/mediactl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

type osControls struct {
	commands chan mediactl.Command
	updates  chan mediactl.PlayState
	closed   atomic.Int32
	failure  error
}

func (c *osControls) Start() (<-chan mediactl.Command, error) { return c.commands, c.failure }
func (c *osControls) Update(s mediactl.PlayState) {
	select {
	case c.updates <- s:
	default:
	}
}
func (c *osControls) Close() error { c.closed.Add(1); return nil }

type testTrack struct {
	playback.Player
	playing bool
}

func (p *testTrack) IsPlaying() bool            { return p.playing }
func (p *testTrack) Pause()                     { p.playing = false }
func (p *testTrack) Play() error                { p.playing = true; return nil }
func (p *testTrack) Position() time.Duration    { return 0 }
func (p *testTrack) Duration() time.Duration    { return time.Minute }
func (p *testTrack) PlaybackEnd() (bool, error) { return false, nil }
func (p *testTrack) Close() error               { return nil }
func (p *testTrack) SetVolume(float64)          {}

func TestMediaWithoutUI(t *testing.T) {
	e := playback.NewEngine(&playback.Controller{Session: playback.Session{Player: &testTrack{playing: true}, IsPlaying: true}})
	h := NewHost(e)
	defer h.Close()
	c := &osControls{commands: make(chan mediactl.Command, 4), updates: make(chan mediactl.PlayState, 8)}
	h.StartOutputs(func() (mediactl.Controller, error) { return c, nil }, false)
	c.commands <- mediactl.Command{Type: mediactl.CmdPause}
	c.commands <- mediactl.Command{Type: mediactl.CmdSetVolume, Volume: .67}
	deadline := time.After(2 * time.Second)
	for {
		select {
		case s := <-c.updates:
			if s.Volume != .67 {
				continue
			}
			if !s.HasTrack || s.Playing || e.Snapshot().IsPlaying {
				t.Fatal("OS state diverged from engine")
			}
			h.Close()
			if c.closed.Load() != 1 || e.Snapshot().HasTrack {
				t.Fatal("shutdown leaked controller or track")
			}
			return
		case <-deadline:
			t.Fatal("OS command required a frontend tick")
		}
	}
}

func TestMediaStartupFailureReleasesController(t *testing.T) {
	h := NewHost(&playback.Controller{})
	c := &osControls{failure: errors.New("unavailable")}
	if _, err := h.AttachMedia(c); !errors.Is(err, c.failure) {
		t.Fatal(err)
	}
	h.Close()
	if c.closed.Load() != 1 {
		t.Fatalf("closed %d times", c.closed.Load())
	}
}
