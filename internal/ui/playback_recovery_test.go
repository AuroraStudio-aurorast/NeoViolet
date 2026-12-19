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
			mountPlayer(m, &endedPlayer{ended: true})
			if m.advanceQueueAtEnd() == nil {
				t.Fatal("EOF did not select a candidate")
			}
			first := m.queueIntent.Entry
			_, cmd := deliver(m, AudioLoadFailedMsg{Generation: m.loadGeneration, Message: "missing", Timer: 90})
			if cmd != nil || m.Loading {
				t.Fatal("shuffle retried automatically")
			}
			if m.stepQueue(1) == nil || m.queueIntent.Entry == first || m.queueIntent.Entry == current {
				t.Fatal("manual next did not try another unplayed candidate")
			}
			_, _ = deliver(m, AudioLoadFailedMsg{Generation: m.loadGeneration, Message: "missing", Timer: 90})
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
	mountPlayer(m, p)
	cmd := m.advanceQueueAtEnd()
	if cmd == nil || p.seekCalled || !m.Loading {
		t.Fatal("EOF did not defer the slow rewind to a load command")
	}
	if m.advanceQueueAtEnd() != nil {
		t.Fatal("rewind was queued again before it finished")
	}
	modeCommand(t, m, "mode order")
	_, _ = deliver(m, cmd())
	if !p.seekCalled || !p.IsPlaying() || core(m).Player != p || m.session.Current != entry || m.Loading {
		t.Fatal("deferred rewind did not resume the originally selected track")
	}
}

func TestRepeatOneSupersededRewindClosesOldPlayer(t *testing.T) {
	m := loadedModeQueue(t, config.PlaybackRepeatOne)
	p := &slowRewindPlayer{repeatingPlayer: repeatingPlayer{endedPlayer: endedPlayer{ended: true}}}
	mountPlayer(m, p)
	rewind := m.advanceQueueAtEnd()
	result := rewind()
	if m.stepQueue(1) == nil {
		t.Fatal("Next could not supersede the rewind")
	}
	acceptQueueLoad(t, m)
	selected := core(m).Player
	_, _ = deliver(m, result)
	if !p.closeCalled || p.playCalled || core(m).Player != selected || m.Loading {
		t.Fatal("superseded rewind leaked or replaced the new player")
	}
}

func TestRepeatOnePauseDuringRewind(t *testing.T) {
	m := loadedModeQueue(t, config.PlaybackRepeatOne)
	p := &slowRewindPlayer{repeatingPlayer: repeatingPlayer{endedPlayer: endedPlayer{ended: true}}}
	mountPlayer(m, p)
	rewind := m.advanceQueueAtEnd()
	if r, ok := m.host.Transport(ipc.Message{Type: "pause"}); !ok || r.Err != nil {
		t.Fatal(r.Err)
	}
	_, _ = deliver(m, rewind())
	if core(m).Player != p || !p.seekCalled || p.IsPlaying() || p.playCalled || m.Loading {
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
			mountPlayer(m, p)
			rewind := m.advanceQueueAtEnd()
			var result any
			if order != "worker not started" {
				result = rewind()
			}
			if m.stepQueue(1) == nil {
				t.Fatal("could not request next track")
			}
			if order == "rewind first" {
				deliver(m, result)
				if !m.Loading || core(m).Pending == nil {
					t.Fatal("rewind discarded the replacement")
				}
			}
			deliver(m, AudioLoadFailedMsg{Generation: m.loadGeneration, Message: "missing", Timer: 90})
			if order == "worker not started" {
				result = rewind()
			}
			if order != "rewind first" {
				deliver(m, result)
			}
			if p.closeCalled || core(m).Player != p || !p.IsPlaying() || m.Loading || m.session.Current != id || !m.Error.Visible {
				t.Fatal("failed switch lost the original track or hid the error")
			}
		})
	}
}

func TestRepeatOneImmediateSwitchCancelsRewind(t *testing.T) {
	m := loadedModeQueue(t, config.PlaybackRepeatOne)
	m.Config.TrackSwitchMode = config.TrackSwitchImmediate
	p := &slowRewindPlayer{repeatingPlayer: repeatingPlayer{endedPlayer: endedPlayer{ended: true}}}
	mountPlayer(m, p)
	result := m.advanceQueueAtEnd()()
	m.stepQueue(1)
	deliver(m, AudioLoadFailedMsg{Generation: m.loadGeneration, Message: "missing", Timer: 90})
	deliver(m, result)
	if !p.closeCalled || p.playCalled || m.hasAudioTrack() || m.Loading {
		t.Fatal("immediate switch restored the old player")
	}
}

func TestRepeatOneKeepsPauseWhenReplacementFailsToStart(t *testing.T) {
	m := loadedModeQueue(t, config.PlaybackRepeatOne)
	m.Config.TrackSwitchMode = config.TrackSwitchOnSuccess
	p := &slowRewindPlayer{repeatingPlayer: repeatingPlayer{endedPlayer: endedPlayer{ended: true}}}
	mountPlayer(m, p)
	result := m.advanceQueueAtEnd()()
	m.stepQueue(1)
	if r, ok := m.host.Transport(ipc.Message{Type: "pause"}); !ok || r.Err != nil {
		t.Fatal(r.Err)
	}
	candidate := &switchPlayer{playErr: errors.New("cannot start")}
	deliver(m, AudioLoadedMsg{Player: candidate, Path: m.queueIntent.Track.Path, Generation: m.loadGeneration})
	deliver(m, result)
	if !candidate.closeCalled || p.closeCalled || core(m).Player != p || p.IsPlaying() || m.Loading {
		t.Fatal("failed playback did not restore the paused player")
	}
}
