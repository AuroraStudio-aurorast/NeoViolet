package ui

import (
	"errors"
	"testing"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/ipc"
)

func TestShuffleNextSkipsConsecutiveLoadFailures(t *testing.T) {
	for _, policy := range []string{config.TrackSwitchOnSuccess, config.TrackSwitchImmediate} {
		t.Run(policy, func(t *testing.T) {
			m := loadedModeQueue(t, config.PlaybackShuffle)
			m.Config.TrackSwitchMode = policy
			current := m.session.Current
			m.Audio.Player = &endedPlayer{ended: true}
			if m.advanceQueueAtEnd() == nil {
				t.Fatal("EOF did not select a candidate")
			}
			first := m.queueIntent.Entry
			_, cmd := m.Update(AudioLoadFailedMsg{Generation: m.loadGeneration, Message: "missing", Timer: 90})
			if cmd != nil || m.Loading {
				t.Fatal("shuffle retried automatically")
			}
			if m.stepQueue(1) == nil || m.queueIntent.Entry == first || m.queueIntent.Entry == current {
				t.Fatal("manual next did not try another unplayed candidate")
			}
			_, _ = m.Update(AudioLoadFailedMsg{Generation: m.loadGeneration, Message: "missing", Timer: 90})
			if m.stepQueue(1) != nil || m.Loading || m.queueIntent != nil {
				t.Fatal("an exhausted round immediately retried failed tracks")
			}
			if m.stepQueue(1) == nil || m.queueIntent.Entry == current {
				t.Fatal("manual next could not retry after exhaustion")
			}
			acceptQueueLoad(t, m)
			if m.stepQueue(-1) == nil || m.queueIntent.Entry != current {
				t.Fatal("failed loads altered listening history")
			}
		})
	}
}

func TestShuffleNextDoesNotStartIdleQueue(t *testing.T) {
	m := queueFixture(t)
	m.appendQueue(m.pages.visible[0])
	modeCommand(t, m, "mode shuffle")
	if cmd := pageKey(m, '>', ">"); cmd != nil || m.queueIntent != nil || m.Loading {
		t.Fatal("Next started a queue without a current track")
	}
}

type slowRewindPlayer struct{ repeatingPlayer }

func (*slowRewindPlayer) RewindMayBlock() bool { return true }

func TestRepeatOneSlowRewindIsDeferred(t *testing.T) {
	m := loadedModeQueue(t, config.PlaybackRepeatOne)
	entry := m.session.Current
	p := &slowRewindPlayer{repeatingPlayer: repeatingPlayer{endedPlayer: endedPlayer{ended: true}}}
	m.Audio.Player = p
	cmd := m.advanceQueueAtEnd()
	if cmd == nil || p.seekCalled || !m.Loading {
		t.Fatal("EOF did not defer the slow rewind to a load command")
	}
	if m.advanceQueueAtEnd() != nil {
		t.Fatal("rewind was queued again before it finished")
	}
	modeCommand(t, m, "mode order")
	_, _ = m.Update(cmd())
	if !p.seekCalled || !p.IsPlaying() || m.Audio.Player != p || m.session.Current != entry || m.Loading {
		t.Fatal("deferred rewind did not resume the originally selected track")
	}
}

func TestRepeatOneSupersededRewindClosesOldPlayer(t *testing.T) {
	m := loadedModeQueue(t, config.PlaybackRepeatOne)
	p := &slowRewindPlayer{repeatingPlayer: repeatingPlayer{endedPlayer: endedPlayer{ended: true}}}
	m.Audio.Player = p
	rewind := m.advanceQueueAtEnd()
	result := rewind()
	if m.stepQueue(1) == nil {
		t.Fatal("Next could not supersede the rewind")
	}
	acceptQueueLoad(t, m)
	selected := m.Audio.Player
	_, _ = m.Update(result)
	if !p.closeCalled || p.playCalled || m.Audio.Player != selected || m.Loading {
		t.Fatal("superseded rewind leaked or replaced the new player")
	}
}

func TestRepeatOnePauseDuringRewind(t *testing.T) {
	m := loadedModeQueue(t, config.PlaybackRepeatOne)
	p := &slowRewindPlayer{repeatingPlayer: repeatingPlayer{endedPlayer: endedPlayer{ended: true}}}
	m.Audio.Player = p
	rewind := m.advanceQueueAtEnd()
	if _, err := m.ipcRequest(ipc.Message{Type: "pause"}); err != nil {
		t.Fatal(err)
	}
	_, _ = m.Update(rewind())
	if m.Audio.Player != p || !p.seekCalled || p.IsPlaying() || p.playCalled || m.Loading {
		t.Fatal("pause request did not carry through the rewind")
	}
}

func TestRepeatOneKeepsRewindOnFailedSwitch(t *testing.T) {
	for _, order := range []string{"rewind first", "failure first", "worker not started"} {
		t.Run(order, func(t *testing.T) {
			m := loadedModeQueue(t, config.PlaybackRepeatOne)
			m.Config.TrackSwitchMode = config.TrackSwitchOnSuccess
			id := m.session.Current
			p := &slowRewindPlayer{repeatingPlayer: repeatingPlayer{endedPlayer: endedPlayer{ended: true}}}
			m.Audio.Player = p
			rewind := m.advanceQueueAtEnd()
			var result any
			if order != "worker not started" {
				result = rewind()
			}
			if m.stepQueue(1) == nil {
				t.Fatal("could not request next track")
			}
			if order == "rewind first" {
				m.Update(result)
				if !m.Loading || m.pendingLoad == nil {
					t.Fatal("rewind discarded the replacement")
				}
			}
			m.Update(AudioLoadFailedMsg{Generation: m.loadGeneration, Message: "missing", Timer: 90})
			if order == "worker not started" {
				result = rewind()
			}
			if order != "rewind first" {
				m.Update(result)
			}
			if p.closeCalled || m.Audio.Player != p || !p.IsPlaying() || m.Loading || m.session.Current != id || !m.Error.Visible {
				t.Fatal("failed switch lost the original track or hid the error")
			}
		})
	}
}

func TestRepeatOneImmediateSwitchCancelsRewind(t *testing.T) {
	m := loadedModeQueue(t, config.PlaybackRepeatOne)
	m.Config.TrackSwitchMode = config.TrackSwitchImmediate
	p := &slowRewindPlayer{repeatingPlayer: repeatingPlayer{endedPlayer: endedPlayer{ended: true}}}
	m.Audio.Player = p
	result := m.advanceQueueAtEnd()()
	m.stepQueue(1)
	m.Update(AudioLoadFailedMsg{Generation: m.loadGeneration, Message: "missing", Timer: 90})
	m.Update(result)
	if !p.closeCalled || p.playCalled || m.hasAudioTrack() || m.Loading {
		t.Fatal("immediate switch restored the old player")
	}
}

func TestRepeatOneKeepsPauseWhenReplacementFailsToStart(t *testing.T) {
	m := loadedModeQueue(t, config.PlaybackRepeatOne)
	m.Config.TrackSwitchMode = config.TrackSwitchOnSuccess
	p := &slowRewindPlayer{repeatingPlayer: repeatingPlayer{endedPlayer: endedPlayer{ended: true}}}
	m.Audio.Player = p
	result := m.advanceQueueAtEnd()()
	m.stepQueue(1)
	if _, err := m.ipcRequest(ipc.Message{Type: "pause"}); err != nil {
		t.Fatal(err)
	}
	candidate := &switchPlayer{playErr: errors.New("cannot start")}
	m.Update(AudioLoadedMsg{Player: candidate, Path: m.queueIntent.Track.Path, Generation: m.loadGeneration})
	m.Update(result)
	if !candidate.closeCalled || p.closeCalled || m.Audio.Player != p || p.IsPlaying() || m.Loading {
		t.Fatal("failed playback did not restore the paused player")
	}
}
