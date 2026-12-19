package ui

import (
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
)

type blockedRewindPlayer struct {
	slowRewindPlayer
	entered chan struct{}
	resume  chan struct{}
	closes  atomic.Int32
}

func (p *blockedRewindPlayer) Seek(pos time.Duration) error {
	close(p.entered)
	<-p.resume
	return p.slowRewindPlayer.Seek(pos)
}

func (p *blockedRewindPlayer) Close() error {
	p.closes.Add(1)
	return p.slowRewindPlayer.Close()
}

func TestBlockedRewindOwnership(t *testing.T) {
	for _, action := range []string{"quit", "switch", "failed switch"} {
		t.Run(action, func(t *testing.T) {
			m := loadedModeQueue(t, config.PlaybackRepeatOne)
			m.Config.TrackSwitchMode = config.TrackSwitchOnSuccess
			p := &blockedRewindPlayer{entered: make(chan struct{}), resume: make(chan struct{})}
			p.ended = true
			m.Audio.Player = p
			rewind := m.advanceQueueAtEnd()
			if rewind == nil {
				t.Fatal("missing rewind")
			}
			result := make(chan tea.Msg, 1)
			go func() { result <- rewind() }()
			select {
			case <-p.entered:
			case <-time.After(2 * time.Second):
				close(p.resume)
				t.Fatal("rewind did not reach Seek")
			}
			timeout := time.AfterFunc(2*time.Second, func() { close(p.resume) })
			if action == "quit" {
				m.Close()
			} else {
				m.stepQueue(1)
				if action == "switch" {
					acceptQueueLoad(t, m)
				} else {
					m.Update(AudioLoadFailedMsg{Generation: m.loadGeneration, Message: "unavailable", Timer: 90})
				}
			}
			if !timeout.Stop() {
				t.Fatal("UI waited for Seek")
			}
			selected := m.Audio.Player
			if p.closes.Load() != 0 {
				t.Error("closed player during Seek")
			}
			close(p.resume)
			select {
			case msg := <-result:
				if msg != nil {
					m.Update(msg)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("rewind did not return")
			}
			if action == "failed switch" {
				if p.closes.Load() != 0 || m.Audio.Player != p || !p.IsPlaying() {
					t.Fatal("failed switch lost the original player")
				}
			} else if p.closes.Load() != 1 || m.Audio.Player != selected {
				t.Fatal("late rewind changed the player or closed it incorrectly")
			}
		})
	}
}
