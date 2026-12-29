package playback

import (
	"errors"
	"fmt"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
)

// A settings change can select a future factory while preparation is in
// flight. Keep the identity of the worker's factory stable until acceptance.
type backendLoad struct {
	retry            *fallbackAttempt
	name             string
	replacement      PlayerFactory // Only a live switch replaces the selected factory.
	selectionChanged bool
}

func (c *Controller) resolveBackend(name, executable string) (PlayerFactory, error) {
	if c.Resolve == nil || name == "" {
		return nil, errors.New("playback backend unavailable")
	}
	factory, err := c.Resolve(name, executable)
	if err == nil && factory == nil {
		return nil, errors.New("missing player factory")
	}
	return factory, err
}

func (c *Controller) switchBackend(name, executable string, nextOnly bool) Result {
	if !nextOnly && (c.Pending != nil || c.rewind != nil) {
		return c.result(BackendSwitchFailed, errors.New("wait for playback to finish loading"))
	}
	factory, err := c.resolveBackend(name, executable)
	if err != nil {
		return c.result(BackendSwitchFailed, err)
	}
	// Stdin is consumed once. Never reopen a network source during a switch.
	path := c.track.Path
	if nextOnly || c.Player == nil || c.activeBackend == name || path == "stdin" || audiourl.IsHTTP(path) {
		if c.Pending != nil {
			c.loadingBackend.selectionChanged = true
		}
		c.Backend, c.Factory = name, factory
		return c.result(BackendSwitched, nil)
	}
	// Share cancellation with ordinary opens, but keep the track and queue
	// intact even when ordinary opens would stop playback immediately.
	c.LoadID++
	return c.prepare(path, backendLoad{name: name, replacement: factory})
}

func (c *Controller) finishBackendSwitch(load backendLoad, err error) Result {
	if err != nil {
		return c.result(BackendSwitchFailed, err)
	}
	c.activeBackend = load.name
	if !load.selectionChanged {
		c.Backend, c.Factory = load.name, load.replacement
	}
	return c.result(BackendSwitched, nil)
}

// Sample the live transport only after preparation. Leave EOF unconsumed
// so the next poll can still advance the queue if the switch fails.
func alignPosition(current, next Player) error {
	if current == nil {
		return errors.New("track no longer active")
	}
	pos := current.Position()
	if d := next.Duration(); d > 0 && pos >= d {
		return errors.New("position outside replacement track")
	}
	if pos > 0 {
		if err := next.Seek(pos); err != nil {
			return fmt.Errorf("seek: %w", err)
		}
	}
	if ended, err := current.PlaybackEnd(); ended && err == nil {
		return errors.New("track ended during preparation")
	}
	return nil
}
