package ui

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

type candidatePlayer struct {
	mockPlayer
	ctx     context.Context
	openErr error
	data    []byte
}

func (p *candidatePlayer) OpenContext(ctx context.Context, path string) error {
	p.ctx, p.path = ctx, path
	return p.openErr
}

func (p *candidatePlayer) OpenReaderContext(_ context.Context, name string, data []byte) error {
	p.path, p.data = name, data
	return p.openErr
}

func TestAudioLoadUsesConfiguredPlayer(t *testing.T) {
	m, old := currentTrackModel()
	m.Config.SoundfontPath, m.Config.TrackerBackend = "custom.sf2", "gotracker"
	next := &candidatePlayer{}
	core(m).Factory = func(opts playback.Options) playback.LoadablePlayer {
		sf, tracker := opts.SoundfontPath, opts.TrackerBackend
		if sf != "custom.sf2" || tracker != "gotracker" {
			t.Fatalf("wrong playback settings %q %q", sf, tracker)
		}
		return next
	}
	_, cmd := dispatcherModel(t, m, LoadTrackMsg{Path: "next.other"})
	m.Config.TrackerBackend = "auto"
	msg := cmd()
	if next.path != "next.other" || next.playCalled || old.pauseCalled {
		t.Fatal("prepare must open the requested track without switching playback")
	}
	dispatcherModel(t, m, msg)
	if core(m).Player != next || !next.playing || !old.closeCalled || next.ctx.Err() != nil {
		t.Fatal("switch did not transfer ownership of the prepared player")
	}
}

func TestAudioLoadReleasesRejectedPlayer(t *testing.T) {
	for _, reason := range []string{"failed", "superseded"} {
		t.Run(reason, func(t *testing.T) {
			m, old := currentTrackModel()
			next := &candidatePlayer{}
			if reason == "failed" {
				next.openErr = errors.New("unsupported")
			}
			core(m).Factory = func(playback.Options) playback.LoadablePlayer { return next }
			_, cmd := dispatcherModel(t, m, LoadTrackMsg{Path: "next.other"})
			msg := cmd()
			if reason == "superseded" {
				dispatcherModel(t, m, LoadTrackMsg{Path: "newer.other"})
			}
			dispatcherModel(t, m, msg)
			if !next.closeCalled || next.ctx.Err() == nil || next.playCalled || old.closeCalled || core(m).Player != old {
				t.Fatal("rejected candidate leaked or replaced active playback")
			}
		})
	}
}

func TestAudioLoadStdinUsesConfiguredPlayer(t *testing.T) {
	input, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdin
	os.Stdin = input
	t.Cleanup(func() {
		os.Stdin = original
		_ = input.Close()
		_ = writer.Close()
	})
	if _, err := writer.WriteString("audio bytes"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	m := setupModel()
	next := &candidatePlayer{}
	core(m).Factory = func(playback.Options) playback.LoadablePlayer { return next }
	msg := m.startAudioLoad("-")()
	defer core(m).Pending.Cancel()
	loaded, ok := msg.(*playback.Completion)
	if !ok || loaded.Player != next || loaded.Path != "stdin" || next.path != "stdin" || string(next.data) != "audio bytes" {
		t.Fatalf("unexpected stdin load: %#v", msg)
	}
}
