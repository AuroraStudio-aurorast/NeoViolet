// Package collection coordinates library scans and saved playlist tasks.
package collection

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/format"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
)

// Scanner owns the current scan on the application's event loop.
type Scanner struct {
	current *Scan
}

// Scan is a single generation. Its first Next starts the worker.
type Scan struct {
	ctx    context.Context
	cancel context.CancelFunc
	start  func()
	events chan ScanEvent
}

// ScanEvent reports progress, a provisional track list, or a final Result.
type ScanEvent struct {
	Done, Total int
	Tracks      []library.Track
	Result      *library.Result
	Err         error
}

// Cancel invalidates queued events and releases a blocked worker.
func (s *Scanner) Cancel() {
	if s.current != nil {
		s.current.cancel()
		s.current = nil
	}
}

// Current rejects events from a canceled or superseded scan.
func (s *Scanner) Current(scan *Scan) bool {
	return scan != nil && scan == s.current
}

// Rescan replaces any pending scan. Empty roots clear the library immediately
// without starting a worker. A populated view keeps its rows until completion.
func (s *Scanner) Rescan(roots []string, empty bool) *Scan {
	s.Cancel()
	if len(roots) == 0 {
		return nil
	}
	roots = slices.Clone(roots)
	ctx, cancel := context.WithCancel(context.Background())
	scan := &Scan{ctx: ctx, cancel: cancel, events: make(chan ScanEvent, 2)}
	scan.start = sync.OnceFunc(func() { go scan.run(roots, empty) })
	s.current = scan
	return scan
}

// Next blocks for the next update. Cancellation or end of stream returns false.
func (s *Scan) Next() (ScanEvent, bool) {
	if s.ctx.Err() != nil {
		return ScanEvent{}, false
	}
	s.start()
	select {
	case <-s.ctx.Done():
		return ScanEvent{}, false
	case event, ok := <-s.events:
		return event, ok
	}
}

func (s *Scan) run(roots []string, empty bool) {
	defer close(s.events)
	cachePath := ""
	var cached *library.Cache
	if dir, err := config.CacheDir(); err == nil {
		cachePath = filepath.Join(filepath.Dir(dir), "library.json")
		cached, _ = library.LoadCache(cachePath)
	}
	// Partial updates may be dropped while the consumer is busy.
	publish := func(event ScanEvent) {
		select {
		case s.events <- event:
		default:
		}
	}
	options := library.ScanOptions{Cache: cached}
	if empty {
		if cached.MatchesRoots(roots) && len(cached.Entries) > 0 {
			publish(ScanEvent{Tracks: cached.Tracks()})
		} else {
			options.Publish = func(tracks []library.Track) { publish(ScanEvent{Tracks: tracks}) }
		}
	}
	extensions := map[string]bool{}
	include := func(path string) bool {
		ext := strings.ToLower(filepath.Ext(path))
		allowed, ok := extensions[ext]
		if !ok {
			allowed = format.IsCandidate(ext)
			extensions[ext] = allowed
		}
		return allowed
	}
	result, err := library.Scan(s.ctx, roots, include, probeTrack, func(done, total int) {
		publish(ScanEvent{Done: done, Total: total})
	}, options)
	if err == nil && cachePath != "" {
		_ = library.SaveCache(s.ctx, cachePath, result.Cache)
	}
	select {
	case s.events <- ScanEvent{Result: &result, Err: err}:
	case <-s.ctx.Done():
	}
}

func probeTrack(ctx context.Context, path string) (library.Track, error) {
	info, err := format.ProbeFile(ctx, path)
	return library.Track{Title: info.Title, Artist: info.Artist, Album: info.Album, Duration: info.Duration, Format: info.Format}, err
}
