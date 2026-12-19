package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func isolatedPreferences(t *testing.T) Config {
	t.Helper()
	SetXDGConfig(true)
	t.Cleanup(func() { SetXDGConfig(false) })
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := DefaultConfig()
	cfg.DefaultVolume = .4
	return cfg
}

func TestSaveCoordinatorMergesOnlyNewerPlaybackChanges(t *testing.T) {
	for _, changeVolume := range []bool{true, false} {
		t.Run(map[bool]string{true: "volume", false: "mode"}[changeVolume], func(t *testing.T) {
			cfg := isolatedPreferences(t)
			var saves SaveCoordinator
			draft := cfg.Clone()
			draft.SeekStep, draft.DefaultVolume, draft.PlaybackMode = 21, .2, PlaybackShuffle
			job := saves.StartSettings(draft, nil)
			now := time.Now()
			if changeVolume {
				saves.RememberVolume(&cfg, .4, .8, now)
			} else {
				saves.RememberVolume(&cfg, .4, .4, now)
				if saves.RememberMode(&cfg, PlaybackOrder, now) {
					t.Fatal("reaffirming current mode reconfigured playback")
				}
			}
			if saves.StartPlayback(&cfg, now.Add(time.Hour)) != nil || saves.StartSettings(cfg, nil) != nil {
				t.Fatal("another writer started before settings completed")
			}
			saved, volumeCurrent := saves.FinishSettings(job, job.Run(), &cfg)
			if saved == nil || saved.SeekStep != 21 || volumeCurrent == changeVolume {
				t.Fatal("settings or volume revision lost")
			}
			if changeVolume && (saved.DefaultVolume != .8 || saved.PlaybackMode != PlaybackShuffle) {
				t.Fatal("newer volume must win without discarding the saved mode")
			}
			if !changeVolume && (saved.DefaultVolume != .2 || saved.PlaybackMode != PlaybackOrder) {
				t.Fatal("explicit mode must win without discarding the saved volume")
			}
			if err := saves.FlushPlayback(saved, saved.DefaultVolume); err != nil {
				t.Fatal(err)
			}
			disk, err := Load()
			if err != nil || disk.DefaultVolume != saved.DefaultVolume || disk.PlaybackMode != saved.PlaybackMode || disk.SeekStep != 21 {
				t.Fatal("shutdown did not persist merged settings")
			}
		})
	}
}

func TestSaveCoordinatorJoinsDelayedWriterBeforeValidation(t *testing.T) {
	cfg := isolatedPreferences(t)
	var saves SaveCoordinator
	now := time.Now()
	saves.RememberVolume(&cfg, .4, .5, now)
	saves.RememberVolume(&cfg, .5, .7, now.Add(time.Millisecond))
	if saves.StartPlayback(&cfg, now.Add(playbackSaveDelay)) != nil {
		t.Fatal("quiet period was not restarted")
	}
	previous := saves.StartPlayback(&cfg, now.Add(playbackSaveDelay+time.Millisecond))
	if previous == nil || Exists() {
		t.Fatal("expected a deferred playback writer")
	}
	saves.RememberMode(&cfg, PlaybackShuffle, now)
	draft := cfg.Clone()
	draft.SeekStep = 21
	invalid := errors.New("invalid draft")
	job := saves.StartSettings(draft, func(Config) error {
		disk, err := Load()
		if err != nil || disk.DefaultVolume != .7 || disk.PlaybackMode != PlaybackOrder {
			t.Fatal("validation did not follow the earlier immutable snapshot")
		}
		return invalid
	})
	if Exists() {
		t.Fatal("scheduling settings ran the playback writer")
	}
	err := job.Run()
	if saved, _ := saves.FinishSettings(job, err, &cfg); !errors.Is(err, invalid) || saved != nil || !saves.PlaybackPending() {
		t.Fatal("failed settings save lost pending playback changes")
	}
	if err := saves.FlushPlayback(&cfg, cfg.DefaultVolume); err != nil {
		t.Fatal(err)
	}
	if err := saves.FinishPlayback(previous, previous.Run()); err != nil {
		t.Fatal(err)
	}
	disk, err := Load()
	if err != nil || disk.SeekStep != cfg.SeekStep || disk.DefaultVolume != .7 || disk.PlaybackMode != PlaybackShuffle {
		t.Fatal("late worker overwrote playback or saved a rejected draft")
	}
}

func TestSaveCoordinatorFailedPlaybackWaitsForShutdown(t *testing.T) {
	cfg := isolatedPreferences(t)
	dir, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	var saves SaveCoordinator
	now := time.Now()
	saves.RememberVolume(&cfg, .4, .8, now)
	job := saves.StartPlayback(&cfg, now.Add(playbackSaveDelay))
	if err := saves.FinishPlayback(job, job.Run()); err == nil || saves.StartPlayback(&cfg, now.Add(time.Hour)) != nil {
		t.Fatal("failed save was ignored or retried on tick")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := saves.FlushPlayback(&cfg, cfg.DefaultVolume); err != nil {
		t.Fatal(err)
	}
	disk, err := Load()
	if err != nil || disk.DefaultVolume != .8 || saves.PlaybackPending() {
		t.Fatal("shutdown did not retry failed volume write")
	}
}
