package playback

import (
	"context"
	"sync"
)

// Pending protects an exclusive handoff between the preparing worker and
// the owner of the playback session. Closing a canceled worker's result
// never races with the worker's use of the player.
type Pending struct {
	mu       sync.Mutex
	canceled bool
	cancel   context.CancelFunc
	held     Player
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
	p, cancel := l.held, l.cancel
	l.held, l.cancel = nil, nil
	l.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if p != nil {
		_ = p.Close()
	}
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
