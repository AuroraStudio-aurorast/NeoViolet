package playback

import (
	"context"
	"sync"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/media"
)

// Pending protects an exclusive handoff between the preparing worker and
// the owner of the playback session. Closing a canceled worker's result
// never races with the worker's use of the player.
type Pending struct {
	mu       sync.Mutex
	canceled bool
	cancel   context.CancelFunc
	held     Player
	input    *media.Source
}

// NewPending starts an open (nil player) or a deferred rewind (current player).
func NewPending(p Player, cancel context.CancelFunc) *Pending {
	return &Pending{held: p, cancel: cancel}
}

// Cancel revokes any unclaimed result and requests cancellation of in-flight I/O.
func (l *Pending) Cancel() {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.canceled = true
	input := l.input
	l.input = nil
	p, cancel := l.held, l.cancel
	l.held, l.cancel = nil, nil
	l.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if input != nil {
		_ = input.Close()
	}
	if p != nil {
		_ = p.Close()
	}
}

// takeInput gives the worker exclusive ownership until delivery. A canceled
// job that never starts releases its cached media via Cancel instead.
func (l *Pending) takeInput() (*media.Source, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	input := l.input
	l.input = nil
	return input, !l.canceled
}

// Claim transfers the held player, including its request lifetime, to the caller.
func (l *Pending) Claim() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.canceled || l.held == nil {
		return false
	}
	l.held, l.cancel = nil, nil
	return true
}

// Deliver returns ownership to Pending after a worker has stopped using p.
// A canceled operation consumes the player and suppresses delivery.
func (l *Pending) Deliver(p Player) bool {
	l.mu.Lock()
	if l.canceled {
		l.mu.Unlock()
		if p != nil {
			_ = p.Close()
		}
		return false
	}
	l.held = p
	l.mu.Unlock()
	return true
}
