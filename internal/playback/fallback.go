package playback

import (
	"errors"
	"fmt"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/media"
)

// A fallback retries one failed transport, never a failed media file. Keep
// the controller independent of which implementation provides the fallback.
type fallbackAttempt struct {
	from    string
	cause   error
	factory PlayerFactory
}

func (c *Controller) retryBackend(load backendLoad, failed Player, path string, cause error, active bool) (Result, bool) {
	if c.Fallback == nil || load.replacement != nil || load.retry != nil ||
		!errors.Is(cause, ErrBackendUnavailable) {
		return Result{}, false
	}
	fallback := c.Fallback(load.name)
	if fallback == "" || fallback == load.name {
		return Result{}, false
	}
	factory, err := c.resolveBackend(fallback, "")
	if err != nil {
		return Result{}, false
	}
	if !load.selectionChanged && c.Backend == load.name {
		c.Backend, c.Factory = fallback, factory
	}
	var cached *media.Source
	if owner, ok := failed.(interface{ DetachInput() *media.Source }); ok {
		cached = owner.DetachInput()
	}
	// Never consume stdin twice or repeat a potentially signed HTTP request.
	if cached == nil && (path == "stdin" || audiourl.IsHTTP(path)) {
		return Result{}, false
	}
	load.retry = &fallbackAttempt{from: load.name, cause: cause, factory: factory}
	load.name = fallback
	if active {
		c.LoadID++
		load.replacement = factory
		// The next selection was handled above. A different saved selection wins.
		load.selectionChanged = true
	}
	return c.prepareInput(path, load, cached), true
}

func (load backendLoad) recovering() bool { return load.retry != nil && load.replacement != nil }

func (load backendLoad) outcome(r Result) Result {
	if load.retry != nil {
		r.FallbackFrom = load.retry.from
	}
	return r
}

func (load backendLoad) failure(err error) error {
	if load.retry != nil && err != nil {
		return fmt.Errorf("%s failed (%v); %s fallback: %w", load.retry.from, load.retry.cause, load.name, err)
	}
	return err
}
