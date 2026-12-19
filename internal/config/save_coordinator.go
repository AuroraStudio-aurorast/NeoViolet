package config

import (
	"sync"
	"time"
)

const playbackSaveDelay = 250 * time.Millisecond

type revisions struct {
	volume, mode uint64
}

// SaveCoordinator orders explicit settings writes and deferred playback writes.
// Its zero value is ready for use. Only SaveJob.Run may run off the owner thread.
type SaveCoordinator struct {
	revision           revisions
	pending            bool
	due                time.Time
	playback, settings *SaveJob
}

// SaveJob owns a snapshot. Run joins an already running or completed write,
// so a late worker cannot overwrite settings committed at shutdown.
type SaveJob struct {
	snapshot Config
	revision revisions
	pending  bool
	run      func() error
}

// Run writes the snapshot once and returns the same result to every caller.
func (j *SaveJob) Run() error { return j.run() }

// PlaybackDue is the quiet period deadline. A zero deadline disables automatic retries.
func (s *SaveCoordinator) PlaybackDue() time.Time { return s.due }

// PlaybackPending reports changes still waiting to be included in a save.
func (s *SaveCoordinator) PlaybackPending() bool { return s.pending }

// PlaybackJob returns the active playback write, if any.
func (s *SaveCoordinator) PlaybackJob() *SaveJob { return s.playback }

func (s *SaveCoordinator) schedule(now time.Time) {
	s.pending = true
	s.due = now.Add(playbackSaveDelay)
}

// RememberVolume tracks the volume actually accepted by the player.
func (s *SaveCoordinator) RememberVolume(cfg *Config, before, volume float64, now time.Time) {
	if before != volume {
		s.revision.volume++
	}
	if cfg.DefaultVolume != volume {
		cfg.DefaultVolume = volume
		s.schedule(now)
	}
}

// RememberMode returns whether playback must be reconfigured. Reaffirming the
// current mode can still supersede a different mode in a pending settings save.
func (s *SaveCoordinator) RememberMode(cfg *Config, mode string, now time.Time) bool {
	current := cfg.PlaybackMode
	if !ValidPlaybackMode(current) {
		current = PlaybackOrder
	}
	changed := current != mode
	if changed || (s.settings != nil && s.settings.snapshot.PlaybackMode != mode) {
		cfg.PlaybackMode = mode
		s.revision.mode++
		s.schedule(now)
	}
	return changed
}

// StartPlayback takes a snapshot only once the quiet period has elapsed.
func (s *SaveCoordinator) StartPlayback(cfg *Config, now time.Time) *SaveJob {
	if !s.pending || s.playback != nil || s.settings != nil || s.due.IsZero() || now.Before(s.due) {
		return nil
	}
	job := &SaveJob{snapshot: cfg.Clone(), revision: s.revision}
	job.run = sync.OnceValue(job.snapshot.Save)
	s.playback = job
	s.pending = false
	return job
}

// FinishPlayback records a worker result and ignores superseded writes.
func (s *SaveCoordinator) FinishPlayback(job *SaveJob, err error) error {
	if job == nil || s.playback != job {
		return nil
	}
	s.playback = nil
	if err != nil {
		s.pending = true
		// Wait for another change or shutdown instead of retrying on every tick.
		if s.revision == job.revision {
			s.due = time.Time{}
		}
	}
	return err
}

// StartSettings supersedes pending playback changes already included in cfg.
// The worker joins the earlier write before validation, off the owner thread.
// A second settings save must wait for FinishSettings.
func (s *SaveCoordinator) StartSettings(cfg Config, validate func(Config) error) *SaveJob {
	if s.settings != nil {
		return nil
	}
	previous := s.playback
	job := &SaveJob{snapshot: cfg.Clone(), revision: s.revision, pending: s.pending || previous != nil}
	job.run = sync.OnceValue(func() error {
		if previous != nil {
			_ = previous.Run()
		}
		if validate != nil {
			if err := validate(job.snapshot); err != nil {
				return err
			}
		}
		return job.snapshot.Save()
	})
	s.settings = job
	s.playback = nil
	s.pending = false
	return job
}

// FinishSettings merges newer playback changes into the saved preferences.
// A nil result means the job failed or was superseded. The bool indicates
// whether the saved volume is still current and can be applied to the player.
func (s *SaveCoordinator) FinishSettings(job *SaveJob, err error, live *Config) (*Config, bool) {
	if job == nil || s.settings != job {
		return nil, false
	}
	s.settings = nil
	if err != nil {
		s.pending = s.pending || job.pending
		return nil, false
	}
	cfg := job.snapshot.Clone()
	if s.revision.mode != job.revision.mode {
		cfg.PlaybackMode = live.PlaybackMode
	}
	current := s.revision.volume == job.revision.volume
	if !current {
		cfg.DefaultVolume = live.DefaultVolume
	}
	return &cfg, current
}

// FlushPlayback joins the running job and retries any remaining changes.
// The owner must finish explicit settings saves before flushing playback.
func (s *SaveCoordinator) FlushPlayback(cfg *Config, volume float64) error {
	var err error
	if job := s.playback; job != nil {
		err = s.FinishPlayback(job, job.Run())
	}
	if s.pending {
		cfg.DefaultVolume = volume
		if retryErr := cfg.Save(); retryErr != nil {
			s.due = time.Time{}
			return retryErr
		}
		s.pending = false
	}
	return err
}
