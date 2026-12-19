package ui

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/app"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/ipc"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

type autonomousPlayer struct {
	candidatePlayer
	ended atomic.Bool
}

func (p *autonomousPlayer) PlaybackEnd() (bool, error) { return p.ended.Load(), nil }

func TestFrontendResumesAfterAutomaticAdvance(t *testing.T) {
	created := make(chan *autonomousPlayer, 2)
	engine := playback.NewEngine(&playback.Controller{Factory: func(playback.Options) playback.LoadablePlayer {
		p := &autonomousPlayer{}
		created <- p
		return p
	}})
	cfg := config.DefaultConfig()
	cfg.Lyrics.Enabled = false
	cfg.Accent.AutoAccent = boolPtr(false)
	m := NewModel("", &cfg, nil, app.NewHost(engine), 0)
	defer m.Close()
	m.selectTracks([]library.Track{{Path: "first.wav"}, {Path: "second.wav"}}, 0)
	deadline := time.After(3 * time.Second)
	await := func(path string) {
		t.Helper()
		for engine.Snapshot().Path != path {
			select {
			case <-deadline:
				t.Fatalf("timed out waiting for %s", path)
			case <-time.After(time.Millisecond):
			}
		}
	}
	await("first.wav")
	first := engine.Snapshot().TrackID
	(<-created).ended.Store(true)
	await("second.wav")
	// No Update, View, or tick was required to start either track.
	for m.activeGeneration != engine.Snapshot().TrackID {
		cmd := m.waitPlayback()
		result := make(chan any, 1)
		go func() { result <- cmd() }()
		select {
		case <-deadline:
			t.Fatal("frontend lost an acceptance event")
		case msg := <-result:
			m.Update(msg)
		}
	}
	if m.Loading || m.Audio.CurrentSong != "second.wav" || m.Audio.CurrentPath() != "second.wav" || m.session.CurrentIndex() != 1 || app.MediaState(engine.Snapshot()).Title != "second.wav" {
		t.Fatal("display did not catch up with engine")
	}
	if r, ok := m.host.Transport(ipc.Message{Type: "play_pause", TrackID: &first}); !ok || r.Err == nil || !engine.Snapshot().IsPlaying {
		t.Fatal("stale control affected new track")
	}
	if r, ok := m.host.Transport(ipc.Message{Type: "pause"}); !ok || r.Err != nil || engine.Snapshot().IsPlaying {
		t.Fatal("pause did not reach engine")
	}
	m.Close()
	if engine.Snapshot().HasTrack {
		t.Fatal("engine remained active after shutdown")
	}
}

func TestPlaybackRecoversFromCoalescedEvents(t *testing.T) {
	m := setupModel()
	defer m.Close()
	s := playback.Snapshot{LoadID: 42, TrackID: 41, HasTrack: true, Title: "Latest", Path: "latest.wav", Revision: 100}
	m.playbackEvent(playback.Result{Event: playback.Rewound, Snapshot: s, Resync: true})
	if m.Audio.CurrentSong != "Latest" || m.Loading || m.activeGeneration != 41 || m.loadGeneration != 42 {
		t.Fatal("failed to restore latest presentation")
	}
	s.TrackID, s.LoadID, s.Title = 40, 40, "Older"
	m.playbackEvent(playback.Result{Event: playback.Accepted, Snapshot: s, Resync: true})
	if m.Audio.CurrentSong != "Latest" {
		t.Fatal("restored an obsolete track")
	}
}
