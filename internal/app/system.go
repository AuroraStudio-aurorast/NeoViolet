package app

import (
	"fmt"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/logger"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/mediactl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

// Media applies an OS command against the live track, including background rewind.
func (h *Host) Media(input mediactl.Command) playback.Result {
	cmd, ok := MediaCommand(input)
	if !ok || (!h.driver.Snapshot().HasTrack && cmd.Kind != playback.Next && cmd.Kind != playback.Previous) {
		return playback.Result{}
	}
	r := h.driver.Submit(cmd)
	h.publishMedia()
	return r
}

// AttachMedia registers one controller. The host owns it even on startup failure.
func (h *Host) AttachMedia(ctl mediactl.Controller) (<-chan mediactl.Command, error) {
	commands, err := ctl.Start()
	if err != nil {
		_ = ctl.Close()
		return nil, err
	}
	h.mediaMu.Lock()
	defer h.mediaMu.Unlock()
	select {
	case <-h.stop:
		_ = ctl.Close()
		return nil, playback.ErrClosed
	default:
	}
	if h.media != nil {
		_ = ctl.Close()
		return nil, fmt.Errorf("media controls already attached")
	}
	h.media = ctl
	return commands, nil
}

func (h *Host) publishMedia() {
	h.mediaMu.Lock()
	defer h.mediaMu.Unlock()
	if h.media != nil {
		h.media.Update(MediaState(display(h.driver.Snapshot())))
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
			h.publishMedia()
		}
	}
}
