package app

import (
	"image"
	"math"
	"testing"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/ipc"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/mediactl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback/queue"
)

func TestIPCTransport(t *testing.T) {
	s := playback.Snapshot{TrackID: 42, HasTrack: true, Duration: time.Minute}
	for _, tc := range []struct {
		m        ipc.Message
		kind     playback.Kind
		position time.Duration
	}{
		{ipc.Message{Type: "play"}, playback.Play, 0},
		{ipc.Message{Type: "pause"}, playback.Pause, 0},
		{ipc.Message{Type: "play_pause"}, playback.Toggle, 0},
		{ipc.Message{Type: "set_volume", Volume: new(0.0)}, playback.SetVolume, 0},
		{ipc.Message{Type: "seek", Position: new(0.0)}, playback.Seek, 0},
		{ipc.Message{Type: "seek", Position: new(1.125)}, playback.Seek, 1125 * time.Millisecond},
		{ipc.Message{Type: "seek", Position: new(99.0)}, playback.Seek, time.Minute},
		{ipc.Message{Type: "seek_relative", TrackID: new(42), Delta: new(-.125)}, playback.SeekRelative, -125 * time.Millisecond},
	} {
		cmd, ok, err := IPCCommand(tc.m, s)
		if err != nil || !ok || cmd.Kind != tc.kind || cmd.Position != tc.position || cmd.Volume != 0 {
			t.Fatalf("%s = %+v, %v, %v", tc.m.Type, cmd, ok, err)
		}
	}
	if _, ok, err := IPCCommand(ipc.Message{Type: "open"}, s); ok || err != nil {
		t.Fatal("open must be handled by the host")
	}
	s.Rewinding = true
	if cmd, ok, err := IPCCommand(ipc.Message{Type: "play_pause"}, s); !ok || err != nil || cmd.Kind != playback.Toggle {
		t.Fatal("unqualified toggle cannot reach rewind")
	}
}

func TestTrackIdentityGuards(t *testing.T) {
	for _, kind := range []string{"seek_relative", "play_pause"} {
		m := ipc.Message{Type: kind, TrackID: new(42), Delta: new(1.0)}
		for _, s := range []playback.Snapshot{
			{TrackID: 42},
			{TrackID: 41, HasTrack: true},
			{TrackID: 42, HasTrack: true, Loading: true},
			{TrackID: 42, HasTrack: true, Rewinding: true},
		} {
			if _, ok, err := IPCCommand(m, s); !ok || err == nil || err.Error() != "requested track is no longer available" {
				t.Fatalf("%s allowed stale track %+v: %v", kind, s, err)
			}
		}
		cmd, ok, err := IPCCommand(m, playback.Snapshot{TrackID: 42, HasTrack: true})
		*m.TrackID = 99
		if !ok || err != nil || cmd.ExpectedTrack == nil || *cmd.ExpectedTrack != 42 {
			t.Fatalf("%s lost original track guard", kind)
		}
	}
}

func TestIPCValidation(t *testing.T) {
	s := playback.Snapshot{HasTrack: true, TrackID: 1}
	invalid := func(m ipc.Message, want string) {
		t.Helper()
		if _, ok, err := IPCCommand(m, s); !ok || err == nil || err.Error() != want {
			t.Errorf("%s error = %v, want %q", m.Type, err, want)
		}
	}
	limit := float64(math.MaxInt64) / float64(time.Second)
	for _, v := range []*float64{nil, new(math.NaN()), new(math.Inf(-1)), new(math.Inf(1)), &limit, new(-limit)} {
		invalid(ipc.Message{Type: "seek_relative", TrackID: new(1), Delta: v}, "delta must be a valid number of seconds")
		invalid(ipc.Message{Type: "seek", Position: v}, "position must be a nonnegative number of seconds")
		invalid(ipc.Message{Type: "set_volume", Volume: v}, "volume must be between 0 and 1")
	}
	invalid(ipc.Message{Type: "seek_relative", Delta: new(1.0)}, "requested track is no longer available")
	invalid(ipc.Message{Type: "seek", Position: new(-.01)}, "position must be a nonnegative number of seconds")
	invalid(ipc.Message{Type: "set_volume", Volume: new(1.01)}, "volume must be between 0 and 1")
	s.Rewinding = true
	invalid(ipc.Message{Type: "seek", Position: new(0.0)}, "no audio loaded")
	s = playback.Snapshot{}
	invalid(ipc.Message{Type: "play"}, "no audio loaded")
}

func TestMediaCommand(t *testing.T) {
	for _, tc := range []struct {
		m        mediactl.Command
		kind     playback.Kind
		position time.Duration
	}{
		{mediactl.Command{Type: mediactl.CmdPlay}, playback.Play, 0},
		{mediactl.Command{Type: mediactl.CmdPause}, playback.Pause, 0},
		{mediactl.Command{Type: mediactl.CmdPlayPause}, playback.Toggle, 0},
		{mediactl.Command{Type: mediactl.CmdStop}, playback.Stop, 0},
		{mediactl.Command{Type: mediactl.CmdNext}, playback.Next, 0},
		{mediactl.Command{Type: mediactl.CmdPrev}, playback.Previous, 0},
		{mediactl.Command{Type: mediactl.CmdSeek, Value: -1234}, playback.SeekRelative, -1234 * time.Microsecond},
		{mediactl.Command{Type: mediactl.CmdSetPosition, Value: 1000001}, playback.Seek, time.Second + time.Microsecond},
		{mediactl.Command{Type: mediactl.CmdSetVolume, Volume: .75}, playback.SetVolume, 0},
	} {
		if cmd, ok := MediaCommand(tc.m); !ok || cmd.Kind != tc.kind || cmd.Position != tc.position || cmd.Volume != tc.m.Volume {
			t.Fatalf("%+v = %+v, %v", tc.m, cmd, ok)
		}
	}
	for _, m := range []mediactl.Command{{Type: -1}, {Type: mediactl.CmdSeek, Value: math.MinInt64}, {Type: mediactl.CmdSetPosition, Value: math.MaxInt64}, {Type: mediactl.CmdSetVolume, Volume: math.NaN()}} {
		if _, ok := MediaCommand(m); ok {
			t.Errorf("accepted %+v", m)
		}
	}
}

func TestProjection(t *testing.T) {
	s := playback.Snapshot{
		TrackID: 3, Revision: 88, SeekRevision: 22, Title: "Song", Artist: "Artist", Album: "Album",
		Path:     "https://user:password@example.org/audio?token=signed#chapter", // #nosec G101 -- dummy credentials exercise redaction.
		HasTrack: true, IsPlaying: true, Loading: true, Duration: 90 * time.Second,
		Elapsed: 1250 * time.Millisecond, Volume: .42, Mode: queue.RepeatOne, Cover: image.Black,
	}
	wantGUI := ipc.PlaybackState{
		TrackID: 3, Title: "Song", Artist: "Artist", Album: "Album", Path: "https://example.org/audio",
		HasTrack: true, Playing: true, Loading: true, Duration: 90, Position: 1.25, Volume: .42,
		DesktopLyrics: true, ConfigDir: "dir",
	}
	if gui := GUIState(s, true, "dir"); gui != wantGUI {
		t.Fatalf("unexpected GUI projection: %+v", gui)
	}
	wantMedia := mediactl.PlayState{
		Title: "Song", Artist: "Artist", Album: "Album", HasTrack: true, Playing: true,
		Duration: 90 * time.Second, Position: 1250 * time.Millisecond, Volume: .42, RepeatOne: true, Cover: image.Black,
	}
	if got := MediaState(s); got != wantMedia {
		t.Fatalf("unexpected OS projection: %+v", got)
	}
	s.Mode = queue.Shuffle
	if state := MediaState(s); state.RepeatOne || !state.Shuffle {
		t.Fatal("shuffle projected incorrectly")
	}
	if GUIState(playback.Snapshot{}, false, "") != (ipc.PlaybackState{}) || MediaState(playback.Snapshot{}) != (mediactl.PlayState{}) {
		t.Fatal("empty snapshot retained old fields")
	}
}
