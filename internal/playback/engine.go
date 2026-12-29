package playback

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback/queue"
)

type submission struct {
	command Command
	reply   chan Result
}

type queueView struct {
	list    queue.Queue
	pending *queue.Intent
}

// Engine serializes a Controller on a dedicated loop. Device callbacks never
// interact with its consumers. Progress is coalesced in the latest snapshot.
type Engine struct {
	requests   chan submission
	completed  chan *Completion
	stop, done chan struct{}
	once       sync.Once
	workers    sync.WaitGroup
	latest     atomic.Pointer[Snapshot]
	list       atomic.Pointer[queueView]
	mu         sync.Mutex
	listeners  map[*Subscription]struct{}
}

// NewEngine takes exclusive ownership of c. Close the engine when its host exits.
func NewEngine(c *Controller) *Engine {
	e := &Engine{requests: make(chan submission), completed: make(chan *Completion), stop: make(chan struct{}), done: make(chan struct{}), listeners: make(map[*Subscription]struct{})}
	e.store(c, c.Snapshot())
	go e.run(c)
	return e
}

// Snapshot is nonblocking and does not access a decoder or device.
func (e *Engine) Snapshot() Snapshot { return *e.latest.Load() }

// Queue returns independent data only when requested by a queue consumer.
func (e *Engine) Queue() (queue.Queue, *queue.Intent) {
	v := e.list.Load()
	return v.list.Snapshot(), v.pending.Clone()
}

// Submit returns after the transition is recorded. Opening a track is
// asynchronous. Its LoadID correlates acceptance, failure or cancellation.
func (e *Engine) Submit(cmd Command) Result {
	r := submission{command: cmd, reply: make(chan Result, 1)}
	select {
	case e.requests <- r:
		return <-r.reply
	case <-e.stop:
		return Result{Err: ErrClosed, Cursor: -1}
	}
}

// Close interrupts I/O, stops the clock and joins all owned workers.
func (e *Engine) Close() {
	e.once.Do(func() { close(e.stop) })
	<-e.done
}

func (e *Engine) run(c *Controller) {
	clock := time.NewTicker(20 * time.Millisecond)
	defer clock.Stop()
	defer close(e.done)
	for {
		select {
		case <-e.stop:
			if c.Pending != nil {
				e.publish(Result{Event: Canceled, Snapshot: c.Snapshot()})
			}
			c.Close()
			e.workers.Wait()
			e.store(c, c.Snapshot())
			e.mu.Lock()
			for s := range e.listeners {
				s.finish()
			}
			e.listeners = nil
			e.mu.Unlock()
			return
		case req := <-e.requests:
			prev := c.Pending
			old := c.Snapshot()
			r := c.Submit(req.command)
			if prev != nil && prev != c.Pending {
				e.publish(Result{Event: Canceled, Snapshot: old})
			}
			// Synchronous backend choices only acknowledge the submitter.
			// Subscribers receive the start and completion of live switches.
			if r.Event == BackendSwitched || r.Event == BackendSwitchFailed {
				e.store(c, r.Snapshot)
				req.reply <- r
				continue
			}
			req.reply <- e.apply(c, r)
		case msg := <-e.completed:
			e.apply(c, c.Complete(msg))
		case <-clock.C:
			if c.Player != nil {
				e.apply(c, c.Submit(Command{Kind: Poll}))
			}
		}
	}
}

func (e *Engine) store(c *Controller, s Snapshot) {
	old := e.latest.Load()
	if old == nil || old.QueueRevision != s.QueueRevision || !s.HasTrack && old.HasTrack && !s.Loading {
		list, pending := c.Queue()
		e.list.Store(&queueView{list: list, pending: pending})
	}
	e.latest.Store(&s)
}

func (e *Engine) apply(c *Controller, r Result) Result {
	work := r.Work
	r.Work = nil
	e.store(c, r.Snapshot)
	if r.Event != Unchanged {
		e.publish(r)
	}
	if work != nil {
		e.workers.Add(1)
		go func() {
			defer e.workers.Done()
			msg := work()
			if msg == nil {
				return
			}
			select {
			case e.completed <- msg:
			case <-e.stop:
				msg.Discard()
			}
		}()
	}
	return r
}

// Limit retained snapshots, especially their decoded cover art.
const maxPendingEvents = 32

// Subscription is a bounded ordered mailbox for discrete transitions. Each listener
// drains its own queue; slow rendering cannot delay playback or steal events.
type Subscription struct {
	owner   *Engine
	mu      sync.Mutex
	pending []Result
	wake    chan struct{}
	closed  bool
}

// Subscribe registers for future events. Snapshot supplies the current state.
func (e *Engine) Subscribe() *Subscription {
	s := &Subscription{owner: e, wake: make(chan struct{}, 1)}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.listeners == nil {
		s.finish()
	} else {
		e.listeners[s] = struct{}{}
	}
	return s
}

func (e *Engine) publish(r Result) {
	r.OpenResult = nil // Only Submit may return the request-specific receipt.
	e.mu.Lock()
	defer e.mu.Unlock()
	for s := range e.listeners {
		s.mu.Lock()
		event := r
		if len(s.pending) >= maxPendingEvents {
			s.pending = nil
			event.Resync = true
		}
		s.pending = append(s.pending, event)
		select {
		case s.wake <- struct{}{}:
		default:
		}
		s.mu.Unlock()
	}
}

// Next waits for the next transition, cancellation or shutdown.
func (s *Subscription) Next(ctx context.Context) (Result, bool) {
	for {
		if ctx.Err() != nil {
			return Result{}, false
		}
		s.mu.Lock()
		if len(s.pending) > 0 {
			v := s.pending[0]
			s.pending[0] = Result{}
			s.pending = s.pending[1:]
			s.mu.Unlock()
			return v, true
		}
		closed := s.closed
		s.mu.Unlock()
		if closed {
			return Result{}, false
		}
		select {
		case <-ctx.Done():
			return Result{}, false
		case <-s.wake:
		}
	}
}

func (s *Subscription) finish() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.wake)
	}
}

// Close unsubscribes and releases unread events.
func (s *Subscription) Close() {
	s.owner.mu.Lock()
	defer s.owner.mu.Unlock()
	delete(s.owner.listeners, s)
	s.finish()
	s.mu.Lock()
	s.pending = nil
	s.mu.Unlock()
}
