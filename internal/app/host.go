package app

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/ipc"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/logger"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/mediactl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

// Host owns playback and external controls. The startup owner lends the
// authenticated socket. No background worker accesses a frontend model.
type Host struct {
	driver  playback.Driver
	media   mediactl.Controller
	mu      sync.Mutex
	gui     publisher
	pending *openRequest
	closed  bool
	stop    chan struct{}
	once    sync.Once
	workers sync.WaitGroup
}

type openRequest struct {
	id         string
	generation int
}

// NewHost takes ownership of a driver. Serial owners feed transitions through
// Observe. An autonomous engine supplies its own independent subscription.
func NewHost(driver playback.Driver) *Host {
	h := &Host{driver: driver, stop: make(chan struct{})}
	if sub := h.Subscribe(); sub != nil {
		h.workers.Go(func() {
			defer sub.Close()
			for {
				r, ok := sub.Next(context.Background())
				if !ok {
					return
				}
				h.Observe(r)
			}
		})
	}
	return h
}

// Subscribe returns a new event feed for autonomous drivers.
func (h *Host) Subscribe() *playback.Subscription {
	if stream, ok := h.driver.(interface{ Subscribe() *playback.Subscription }); ok {
		return stream.Subscribe()
	}
	return nil
}

// Driver supplies the command and snapshot boundary to the frontend.
func (h *Host) Driver() playback.Driver { return h.driver }

// Connect binds state and receipts to a single authenticated connection.
func (h *Host) Connect(server *ipc.Server, session uint64, desktop bool, dir string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || server == nil || session == 0 || server.Session() != session {
		return
	}
	h.gui = publisher{server: server, session: session, desktop: desktop, dir: dir}
	h.pending = nil
	h.gui.push(h.driver.Snapshot(), true)
}

// Disconnect revokes the old peer's receipts without affecting playback.
func (h *Host) Disconnect(session uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.gui.session == session {
		h.gui = publisher{}
		h.pending = nil
	}
}

// Publish updates the desktop preference and optionally forces a full frame.
func (h *Host) Publish(desktop, force bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.closed && h.gui.server != nil {
		h.gui.desktop = desktop
		h.gui.push(h.driver.Snapshot(), force)
	}
}

// HandleIPC consumes transport requests and sends their receipts in wire order.
// Dialogs, preferences and terminal navigation remain with the frontend.
func (h *Host) HandleIPC(event ipc.Event) (playback.Result, bool) {
	if event.Kind != "request" {
		return playback.Result{}, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	g := &h.gui
	if h.closed || g.server == nil || event.Session != g.session || g.server.Session() != event.Session {
		return playback.Result{}, false
	}
	msg := event.Message
	if msg.Type == "get_state" {
		s := h.driver.Snapshot()
		g.push(s, true)
		g.refreshPreferences()
		g.result(msg.RequestID, "succeeded", "")
		return playback.Result{Snapshot: s}, true
	}
	r, handled := h.Transport(msg)
	if !handled {
		return r, false
	}
	switch {
	case r.Err != nil:
		g.result(msg.RequestID, "failed", r.Err.Error())
	case r.Event == playback.Loading:
		h.finish("cancelled", "Superseded by another file")
		g.result(msg.RequestID, "accepted", "")
		if msg.RequestID != "" {
			h.pending = &openRequest{msg.RequestID, r.Snapshot.LoadID}
		}
	default:
		g.result(msg.RequestID, "succeeded", "")
	}
	g.push(h.driver.Snapshot(), false)
	return r, true
}

func (h *Host) finish(status, message string) {
	if h.pending != nil {
		h.gui.result(h.pending.id, status, message)
		h.pending = nil
	}
}

// Observe processes ordered driver events independently of renderer progress.
func (h *Host) Observe(r playback.Result) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.closed && h.media != nil && (r.Event == playback.Accepted || r.Event == playback.Loading && !r.Snapshot.HasTrack) {
		h.media.Update(MediaState(display(h.driver.Snapshot())))
	}
	if h.closed || h.gui.server == nil {
		return
	}
	if p := h.pending; p != nil {
		switch {
		case r.Snapshot.LoadID > p.generation:
			h.finish("cancelled", "Superseded by another file")
		case r.Snapshot.LoadID == p.generation:
			switch r.Event {
			case playback.Accepted:
				h.finish("succeeded", "")
			case playback.Failed:
				h.finish("failed", fmt.Sprintf("Failed to load audio: %v", r.Err))
			case playback.Canceled:
				h.finish("cancelled", "Superseded by another file")
			}
		}
	}
	h.gui.push(h.driver.Snapshot(), false)
}

// Media applies an OS command against the live track, including background rewind.
func (h *Host) Media(input mediactl.Command) playback.Result {
	cmd, ok := MediaCommand(input)
	if !ok || (!h.driver.Snapshot().HasTrack && cmd.Kind != playback.Next && cmd.Kind != playback.Previous) {
		return playback.Result{}
	}
	r := h.driver.Submit(cmd)
	if cmd.Kind == playback.Seek || cmd.Kind == playback.SeekRelative {
		h.publishMedia()
	}
	return r
}

// AttachMedia registers one controller. The host owns it even on startup failure.
func (h *Host) AttachMedia(ctl mediactl.Controller) (<-chan mediactl.Command, error) {
	commands, err := ctl.Start()
	if err != nil {
		_ = ctl.Close()
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.media != nil {
		_ = ctl.Close()
		return nil, fmt.Errorf("media controls already attached or host closed")
	}
	h.media = ctl
	return commands, nil
}

func (h *Host) publishMedia() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.closed && h.media != nil {
		h.media.Update(MediaState(display(h.driver.Snapshot())))
	}
}

// StartOutputs starts OS integration off the rendering thread and samples
// progress even while the terminal is stalled. Call once before Close.
func (h *Host) StartOutputs(factory func() (mediactl.Controller, error), gui bool) {
	if gui {
		h.workers.Go(func() {
			clock := time.NewTicker(50 * time.Millisecond)
			defer clock.Stop()
			for {
				select {
				case <-h.stop:
					return
				case <-clock.C:
					h.mu.Lock()
					if !h.closed && h.gui.server != nil {
						h.gui.push(h.driver.Snapshot(), false)
					}
					h.mu.Unlock()
				}
			}
		})
	}
	if factory != nil {
		h.workers.Go(func() { h.runMedia(factory) })
	}
}

func (h *Host) runMedia(factory func() (mediactl.Controller, error)) {
	ctl, err := factory()
	if err != nil {
		logger.Warn("mediactl: create failed", "err", err)
		return
	}
	commands, err := h.AttachMedia(ctl)
	if err != nil {
		logger.Warn("mediactl: start failed", "err", err)
		return
	}
	clock := time.NewTicker(50 * time.Millisecond)
	defer clock.Stop()
	for {
		select {
		case <-h.stop:
			return
		case c, ok := <-commands:
			if !ok {
				return
			}
			if r := h.Media(c); r.Err != nil {
				logger.Warn("mediactl: command failed", "err", r.Err)
			}
		case <-clock.C:
		}
		h.publishMedia()
	}
}

// Close joins the output workers and releases the driver exactly once.
func (h *Host) Close() {
	h.once.Do(func() {
		h.mu.Lock()
		h.closed = true
		h.finish("cancelled", "Player closed")
		h.gui = publisher{}
		close(h.stop)
		h.mu.Unlock()
		h.driver.Close()
		h.workers.Wait()
		if h.media != nil {
			if err := h.media.Close(); err != nil {
				logger.Warn("mediactl: close failed", "err", err)
			}
		}
	})
}

// Transport validates and applies a transport request without wire receipts.
func (h *Host) Transport(msg ipc.Message) (playback.Result, bool) {
	cmd, handled, err := IPCCommand(msg, h.driver.Snapshot())
	if msg.Type == "open" {
		handled = true
		if !ValidOpenLocation(msg.Path) {
			err = fmt.Errorf("invalid or unsupported audio source: %s", audiourl.Redact(msg.Path))
		}
		cmd = playback.Command{Kind: playback.Open, Path: msg.Path}
	}
	if !handled {
		return playback.Result{}, false
	}
	if err != nil {
		return playback.Result{Err: err}, true
	}
	r := h.driver.Submit(cmd)
	if r.Err != nil && (cmd.Kind == playback.Seek || cmd.Kind == playback.SeekRelative) {
		r.Err = fmt.Errorf("seek failed: %w", r.Err)
	}

	return r, true
}
