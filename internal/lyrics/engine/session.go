package engine

import (
	"context"
	"slices"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics/fetch"
)

// Session owns one track's active lookup and reuses completed hits across
// tracks. Serialize calls to its methods. Only Step.Run runs on a worker.
type Session struct {
	provider Provider
	cache    *fetch.Cache
	cooldown *fetch.RateLimit
	active   *operation
}

type operation struct {
	request Request
	options fetch.Opts
	online  bool
	cancel  context.CancelFunc
}

// NewSession uses an in-memory cooldown if no persisted state is supplied.
func NewSession(provider Provider, cooldown *fetch.RateLimit) Session {
	if cooldown == nil {
		cooldown = fetch.NewRateLimit()
	}
	return Session{provider: provider, cache: fetch.NewCache(), cooldown: cooldown}
}

// Step either provides work to run once or a final outcome. Rejected marks
// an online request declined before dispatch (metadata or cooldown).
type Step struct {
	Request          Request
	Run              func() Result
	Online, Rejected bool
	RetryAfter       time.Duration
	Data             *lyrics.Data
	Err              error
}

// Result belongs to exactly one stage. Return it to Complete on the owner.
type Result struct {
	op   *operation
	data *lyrics.Data
	err  error
}

// Cancel releases pending reservations even if Run hasn't started.
func (s *Session) Cancel() {
	if op := s.active; op != nil {
		op.cancel()
		if op.online {
			s.cache.CancelPending(op.request.Signature(), op.request.Generation)
		}
		s.active = nil
	}
}

// Invalidate discards hits and misses after policy changes. Provider
// cooldowns survive changes to the selected source and track.
func (s *Session) Invalidate() {
	s.Cancel()
	s.cache = fetch.NewCache()
}

// Start supersedes previous work. The session supplies the cache and
// rate limit, while transport settings are captured for both stages.
func (s *Session) Start(r Request, opts fetch.Opts) Step {
	s.Cancel()
	r.Priority = slices.Clone(r.Priority)
	opts.Cache, opts.RateLimit = s.cache, s.cooldown
	if r.Mode == OnlineOnly || r.Mode == Refresh {
		return s.online(r, opts)
	}
	return s.schedule(r, opts, false, r.Local)
}

func (s *Session) online(r Request, opts fetch.Opts) Step {
	data, lookup, err := (Resolver{Provider: s.provider, Options: opts}).Online(r)
	if lookup != nil {
		return s.schedule(r, opts, true, lookup)
	}
	step := Step{Request: r, Online: true, Data: data, Err: err, Rejected: err != nil}
	if err != nil {
		step.RetryAfter = s.cooldown.Remaining(opts.BaseURL)
	}
	return step
}

func (s *Session) schedule(r Request, opts fetch.Opts, online bool, lookup Lookup) Step {
	ctx, cancel := context.WithCancel(context.Background())
	op := &operation{request: r, options: opts, online: online, cancel: cancel}
	s.active = op
	return Step{Request: r, Online: online, Run: func() Result {
		defer cancel()
		data, err := lookup(ctx)
		return Result{op: op, data: data, err: err}
	}}
}

// Complete rejects obsolete and duplicate deliveries. A current automatic
// miss can use metadata that became available while reading the sidecar.
func (s *Session) Complete(result Result, generation int, track fetch.TrackMeta, allowFallback bool) (Step, bool) {
	op := result.op
	if op == nil || op != s.active {
		return Step{}, false
	}
	s.active = nil
	r := op.request
	if generation != r.Generation {
		return Step{}, false
	}
	if op.online && r.Signature() != (Request{Track: track}).Signature() {
		return Step{}, false
	}
	if !op.online && r.Mode == Automatic && result.data == nil && result.err == nil && allowFallback {
		r.Track = track
		return s.online(r, op.options), true
	}
	return Step{Request: r, Online: op.online, Data: result.data, Err: result.err}, true
}
