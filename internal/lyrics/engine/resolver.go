// Package engine resolves lyrics independently of a player, UI or event loop.
// Local discovery and provider work are separate so a caller can schedule
// either stage without blocking on a network request.
package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics/fetch"
)

// Mode describes the source policy for a request.
type Mode uint8

// Automatic permits online fallback. Explicit modes select one source.
const (
	Automatic Mode = iota
	LocalOnly
	OnlineOnly
	Refresh
)

// Request snapshots track identity and selection policy at dispatch.
type Request struct {
	Path                     string
	Mode                     Mode
	Priority                 []string
	Preferred                string
	Generation               int
	Track                    fetch.TrackMeta
	OnlineEnabled, Synthetic bool
}

// Signature identifies a track in the session and disk caches.
func (r Request) Signature() string {
	return fetch.Sign(r.Track.Title, r.Track.Artist, r.Track.Album, r.Track.Duration)
}

// Local preserves the previous track's preferred format only for automatic
// selection. An explicit format is exclusive, including on a parse failure.
func (r Request) Local(ctx context.Context) (*lyrics.Data, error) {
	if r.Path == "" || audiourl.IsHTTP(r.Path) || r.Mode == OnlineOnly || r.Mode == Refresh {
		return nil, nil
	}
	if r.Mode == LocalOnly && r.Preferred != "" {
		return lyrics.ResolveLocal(ctx, r.Path, []string{r.Preferred}, "")
	}
	return lyrics.ResolveLocal(ctx, r.Path, r.Priority, r.Preferred)
}

// Provider retrieves a timed document from an online service.
type Provider func(context.Context, fetch.TrackMeta, fetch.Opts) (*lyrics.Data, error)

// Resolver combines a provider with session caches and transport options.
type Resolver struct {
	Provider Provider
	Options  fetch.Opts
}

// Lookup performs one reserved request. Invoke it once, even if canceled.
type Lookup func(context.Context) (*lyrics.Data, error)

// ErrMetadata indicates the provider lacks a usable artist or title.
var ErrMetadata = errors.New("missing track metadata")

// ErrClearCache identifies a failed explicit refresh.
var ErrClearCache = errors.New("failed to clear lyrics cache")

// Online returns a ready session hit or deferred provider work. Explicit
// selection retries session misses. Only Refresh discards the disk record.
func (s Resolver) Online(r Request) (*lyrics.Data, Lookup, error) {
	if r.Mode == LocalOnly || (r.Mode == Automatic && (!r.OnlineEnabled || r.Synthetic || !slices.Contains(r.Priority, "online"))) {
		return nil, nil, nil
	}
	opts := s.Options
	if r.Track.Title == "" || r.Track.Artist == "" || r.Track.Artist == "Unknown Artist" {
		return nil, nil, ErrMetadata
	}
	sig := r.Signature()
	if r.Mode == Automatic {
		if state, data, ok := opts.Cache.Lookup(sig); ok && state != fetch.CachePending {
			return data, nil, nil
		}
	}
	if opts.RateLimit.Blocked(opts.BaseURL) {
		return nil, nil, fetch.ErrRateLimited
	}
	pending := opts.Cache.Begin(sig, r.Generation, r.Mode != Automatic)
	if pending == nil {
		_, data, _ := opts.Cache.Lookup(sig)
		return data, nil, nil
	}
	return nil, func(ctx context.Context) (*lyrics.Data, error) {
		// Publish once through the reservation. A superseded request cannot
		// overwrite a newer session entry, even if its provider finishes late.
		var data *lyrics.Data
		err := ctx.Err()
		if err == nil && r.Mode == Refresh {
			if removeErr := fetch.RemoveCache(sig); removeErr != nil {
				err = fmt.Errorf("%w: %w", ErrClearCache, removeErr)
			}
		}
		if err == nil {
			opts.BypassDisk = r.Mode == Refresh
			opts.Cache = fetch.NewCache()
			data, err = s.Provider(ctx, r.Track, opts)
			if ctx.Err() != nil {
				data, err = nil, ctx.Err()
			}
		}
		pending.Finish(data, err)
		return data, err
	}, nil
}
