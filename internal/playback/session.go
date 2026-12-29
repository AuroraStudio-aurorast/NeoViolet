package playback

import (
	"errors"
	"fmt"
	"math"
	"time"
)

// Session owns the current transport. Its caller serializes operations.
// Preparing a replacement does not access the active player.
type Session struct {
	Player            Player
	Volume            float64
	IsPlaying         bool
	Duration, Elapsed time.Duration
	Progress          float64
	seekRevision      uint64
	ended             bool
}

// Replace consumes a prepared player. The previous track stays available
// until the candidate has accepted the preset and started successfully.
func (a *Session) Replace(next Player, preset EffectsSettings) error {
	err := a.replace(next, preset, false, false)
	if err != nil {
		_ = next.Close()
	}
	return err
}

// The caller retains a rejected candidate so it can reclaim buffered input.
func (a *Session) replace(next Player, preset EffectsSettings, switching, resumeRecovery bool) error {
	if controller, ok := next.(EffectsController); ok {
		if err := controller.SetEffects(preset); err != nil {
			return fmt.Errorf("apply effects: %w", err)
		}
	} else if preset != (EffectsSettings{}) {
		return errors.New("apply effects: effects unavailable for this playback backend")
	}
	next.SetVolume(a.Volume)
	if switching {
		if err := alignPosition(a.Player, next); err != nil {
			return err
		}
	}
	current := a.Player
	resume := current != nil && current.IsPlaying()
	if resume {
		current.Pause()
	}
	var err error
	if !switching || resume || resumeRecovery {
		err = next.Play()
	}
	if err != nil {
		if resume {
			resumeErr := current.Play()
			a.IsPlaying = current.IsPlaying()
			if resumeErr != nil {
				return fmt.Errorf("start playback: %w; failed to resume current track: %w", err, resumeErr)
			}
		}
		return fmt.Errorf("start playback: %w", err)
	}
	a.Close()
	a.Player = next
	a.Duration = next.Duration()
	a.IsPlaying = next.IsPlaying()
	if switching {
		a.UpdatePosition()
	}
	return nil
}

// Close drops the current track and retains session volume and seek revision.
func (a *Session) Close() {
	if a.Player != nil {
		_ = a.Player.Close()
	}
	*a = Session{Volume: a.Volume, seekRevision: a.seekRevision}
}

// PollEnd reports completion exactly once until a successful replay or seek.
func (a *Session) PollEnd() (bool, error) {
	if a.Player == nil {
		return false, nil
	}
	ended, err := a.Player.PlaybackEnd()
	if !ended {
		a.ended = false
		return false, nil
	}
	if a.ended {
		return false, nil
	}
	a.ended = true
	a.IsPlaying = false
	return true, err
}

// SeekRevision changes on every successful seek, including background rewinds.
func (a *Session) SeekRevision() uint64 { return a.seekRevision }

func (a *Session) markSeek() {
	a.seekRevision++
	a.ended = false
}

// FinishRewind restores ownership after a worker has finished seeking.
func (a *Session) FinishRewind(p Player, play bool, err error) error {
	a.Player = p
	if err != nil {
		return err
	}
	a.markSeek()
	a.SetVolume(a.Volume)
	err = a.SetPlaying(play)
	a.UpdatePosition()
	return err
}

// SetPlaying applies an idempotent playback operation and records actual state.
func (a *Session) SetPlaying(playing bool) error {
	if a.Player == nil {
		return fmt.Errorf("no audio loaded")
	}
	if playing && !a.Player.IsPlaying() {
		if err := a.Player.Play(); err != nil {
			a.IsPlaying = a.Player.IsPlaying()
			return fmt.Errorf("playback failed: %w", err)
		}
		a.ended = false
	} else if !playing && a.Player.IsPlaying() {
		a.Player.Pause()
	}
	a.IsPlaying = a.Player.IsPlaying()
	return nil
}

func clampVolume(v float64) float64 {
	if v > 1.0 {
		return 1.0
	}
	if v < 0 {
		return 0
	}
	return math.Round(v*100) / 100
}

// AdjustVolume changes the volume by the given delta.
func (a *Session) AdjustVolume(delta float64) {
	a.SetVolume(a.Volume + delta)
}

// SetVolume sets the volume to an absolute value.
func (a *Session) SetVolume(vol float64) {
	a.Volume = clampVolume(vol)
	if a.Player != nil {
		a.Player.SetVolume(a.Volume)
	}
}

// UpdatePosition refreshes elapsed/position fields from the player.
func (a *Session) UpdatePosition() {
	if a.Player == nil {
		return
	}
	a.IsPlaying = a.Player.IsPlaying()
	pos := a.Player.Position()
	dur := a.Player.Duration()

	a.Elapsed = pos
	if dur > 0 && a.Duration != dur {
		a.Duration = dur
	}
	if a.Duration > 0 {
		a.Progress = float64(pos) / float64(a.Duration)
		if a.Progress > 1.0 {
			a.Progress = 1.0
		}
		if a.Progress < 0 {
			a.Progress = 0
		}
	} else {
		a.Progress = 0
	}
}

// Rewind pauses the current track and returns to its start.
func (a *Session) Rewind() error {
	if a.Player == nil {
		return nil
	}
	a.Player.Pause()
	return a.SeekPlayer(0)
}

// SeekPlayer seeks the underlying player to the given position.
func (a *Session) SeekPlayer(pos time.Duration) error {
	if a.Player == nil {
		return nil
	}
	err := a.Player.Seek(pos)
	a.IsPlaying = a.Player.IsPlaying()
	if err != nil {
		return err
	}
	a.markSeek()
	a.UpdatePosition()
	return nil
}

// SeekBy applies a relative seek and reports the resulting position.
func (a *Session) SeekBy(delta time.Duration) (time.Duration, error) {
	if a.Player == nil {
		return 0, nil
	}
	current := a.Player.Position()
	if delta > 0 {
		delta = min(delta, math.MaxInt64-current)
	}
	newPos := max(0, current+delta)
	if a.Duration > 0 {
		newPos = min(newPos, a.Duration)
	}
	if err := a.SeekPlayer(newPos); err != nil {
		return current, err
	}
	return newPos, nil
}
