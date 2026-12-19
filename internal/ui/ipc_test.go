package ui

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/ipc"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/mediactl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

func TestDisconnectedGUIQuitFallsBackToLocalCleanup(t *testing.T) {
	m := setupModel()
	player := &mockPlayer{playing: true}
	mountPlayer(m, player)
	m.ipcServer = &ipc.Server{}
	_, cmd := runQuit(m, invocation{})
	if cmd == nil {
		t.Fatal("disconnected GUI prevented local quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("expected graceful quit")
	}
	if !player.closeCalled {
		t.Fatal("player not cleaned up")
	}
}

func ipcModel(t *testing.T) (*Model, net.Conn, *json.Decoder) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	config.SetXDGConfig(true)
	t.Cleanup(func() { config.SetXDGConfig(false) })
	m := setupModel()
	s, err := ipc.NewServer("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	m.ipcServer = s
	contents, err := os.ReadFile(filepath.Join(os.TempDir(), fmt.Sprintf("neoviolet-ipc-%d", os.Getpid())))
	if err != nil {
		t.Fatal(err)
	}
	endpoint := strings.Split(string(contents), "\n")
	conn, err := net.Dial("tcp", endpoint[0])
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintln(conn, endpoint[1]); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bufio.NewReader(conn))
	var hello ipc.Message
	if err := decoder.Decode(&hello); err != nil {
		t.Fatal(err)
	}
	m.Update(<-s.Incoming)
	return m, conn, decoder
}

func TestIPCDispatchDoesNotWaitForPlaybackTick(t *testing.T) {
	m, conn, _ := ipcModel(t)
	player := &mockPlayer{playing: true}
	mountPlayer(m, player)
	m.Audio.IsPlaying = true
	if _, err := fmt.Fprintln(conn, `{"type":"play_pause"}`); err != nil {
		t.Fatal(err)
	}
	dispatchWire(m, <-m.ipcServer.Incoming)
	if !player.pauseCalled {
		t.Fatal("IPC request waited for playback tick")
	}
}

func readIPC(t *testing.T, decoder *json.Decoder, kind, id string) map[string]any {
	t.Helper()
	for {
		var message map[string]any
		if err := decoder.Decode(&message); err != nil {
			t.Fatalf("waiting for %s %s: %v", kind, id, err)
		}
		if message["type"] == kind && (id == "" || message["request_id"] == id) {
			return message
		}
	}
}

func requestIPC(t *testing.T, m *Model, conn net.Conn, raw string) {
	t.Helper()
	if _, err := fmt.Fprintln(conn, raw); err != nil {
		t.Fatal(err)
	}
	dispatchWire(m, <-m.ipcServer.Incoming)
}

func TestIPCReportsInvalidCommandAndInitialStateWithoutLyrics(t *testing.T) {
	m, conn, decoder := ipcModel(t)
	state := readIPC(t, decoder, "state", "")["state"].(map[string]any)
	if state["volume"] != 0.0 || state["has_track"] != false {
		t.Fatalf("initial state: %v", state)
	}
	requestIPC(t, m, conn, `{"type":"seek","request_id":"bad"}`)
	result := readIPC(t, decoder, "result", "bad")
	if result["status"] != "failed" || result["error"] == "" {
		t.Fatalf("missing failed result: %v", result)
	}
}

func TestIPCVolumeAndSeekAcceptZeroAndRejectMissingValues(t *testing.T) {
	m, conn, decoder := ipcModel(t)
	mountPlayer(m, &mockPlayer{duration: time.Minute})
	m.Audio.Duration = time.Minute
	for _, tc := range []struct{ raw, id, status string }{
		{`{"type":"set_volume","request_id":"mute","volume":0}`, "mute", "succeeded"},
		{`{"type":"set_volume","request_id":"missing"}`, "missing", "failed"},
		{`{"type":"seek","request_id":"start","position":0}`, "start", "succeeded"},
		{`{"type":"seek","request_id":"past","position":999}`, "past", "succeeded"},
	} {
		requestIPC(t, m, conn, tc.raw)
		result := readIPC(t, decoder, "result", tc.id)
		if result["status"] != tc.status {
			t.Fatalf("%s: %v", tc.id, result)
		}
	}
	if m.Audio.Volume != 0 {
		t.Fatal("zero volume ignored")
	}
	if got := core(m).Player.Position(); got != time.Minute {
		t.Fatalf("seek not clamped: %v", got)
	}
}

func TestIPCOpenTracksCancellationFailureAndSuccess(t *testing.T) {
	m, conn, decoder := ipcModel(t)
	path := filepath.Join(t.TempDir(), "track.flac")
	if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	raw := func(id string) string {
		data, _ := json.Marshal(map[string]string{"type": "open", "request_id": id, "path": path})
		return string(data)
	}
	requestIPC(t, m, conn, raw("one"))
	if readIPC(t, decoder, "result", "one")["status"] != "accepted" {
		t.Fatal("open not accepted")
	}
	requestIPC(t, m, conn, raw("two"))
	if readIPC(t, decoder, "result", "one")["status"] != "cancelled" {
		t.Fatal("replacement not cancelled")
	}
	readIPC(t, decoder, "result", "two")
	deliver(m, AudioLoadFailedMsg{Generation: m.loadGeneration, Message: "decode failed", Timer: 10})
	if readIPC(t, decoder, "result", "two")["status"] != "failed" {
		t.Fatal("load failure not reported")
	}
	requestIPC(t, m, conn, raw("three"))
	readIPC(t, decoder, "result", "three")
	m.Config.Accent.AutoAccent = boolPtr(false)
	m.Config.Lyrics.Enabled = false
	deliver(m, AudioLoadedMsg{Generation: m.loadGeneration, Path: path, Player: &mockPlayer{duration: time.Minute}})
	if readIPC(t, decoder, "result", "three")["status"] != "succeeded" {
		t.Fatal("load success not reported")
	}
	state := readIPC(t, decoder, "state", "")["state"].(map[string]any)
	if state["title"] != "track.flac" || state["playing"] != true || state["loading"] != false {
		t.Fatalf("loaded state: %v", state)
	}
}

func TestPlaybackInputsKeepActualStateAndVolumePersistenceConsistent(t *testing.T) {
	m, _, _ := ipcModel(t)
	player := &mockPlayer{duration: time.Minute, playing: true}
	mountPlayer(m, player)
	m.Audio.Duration = time.Minute
	dispatchMedia(m, mediactl.Command{Type: mediactl.CmdSetVolume, Volume: 0.25})
	if m.Audio.Volume != 0.25 || m.Components.VolumeBar.Percent() != 0.25 || m.Config.DefaultVolume != 0.25 {
		t.Fatal("system volume diverged from player controls")
	}
	m.Update(SeekMsg{Position: 5 * time.Second})
	if m.Audio.Elapsed != 5*time.Second {
		t.Fatalf("seek snapshot is stale: %v", m.Audio.Elapsed)
	}
}

func TestFailedPlayDoesNotReportPlayingThroughOtherInputs(t *testing.T) {
	m := setupModel()
	player := &switchPlayer{playErr: errors.New("audio device unavailable")}
	mountPlayer(m, player)
	m.togglePlayback()
	if m.Audio.IsPlaying {
		t.Fatal("failed play reported as playing")
	}
}

func TestIPCRejectsCommandsFromAnObsoleteConnection(t *testing.T) {
	m, _, decoder := ipcModel(t)
	readIPC(t, decoder, "state", "")
	player := &mockPlayer{playing: true}
	mountPlayer(m, player)
	m.Audio.IsPlaying = true
	m.Update(ipc.Event{Kind: "request", Session: m.ipcSession + 1, Message: ipc.Message{Type: "pause"}})
	if player.pauseCalled {
		t.Fatal("obsolete command affected player")
	}
}

func TestIPCTrackPlaybackUsesLivePlayer(t *testing.T) {
	m, conn, decoder := ipcModel(t)
	player := &mockPlayer{position: 10 * time.Second, playing: true}
	mountPlayer(m, player)
	m.Audio.Duration = time.Minute
	m.activeGeneration = 3
	for i, step := range []struct {
		command  string
		position time.Duration
		playing  bool
	}{
		{`"type":"seek_relative","delta":15`, 25 * time.Second, true},
		{`"type":"seek_relative","delta":15`, 40 * time.Second, true},
		{`"type":"seek_relative","delta":30`, time.Minute, true},
		{`"type":"seek_relative","delta":-30`, 30 * time.Second, true},
		{`"type":"seek_relative","delta":-45`, 0, true},
		{`"type":"play_pause"`, 0, false},
		{`"type":"play_pause"`, 0, true},
	} {
		id := fmt.Sprintf("action-%d", i)
		requestIPC(t, m, conn, fmt.Sprintf(`{%s,"track_id":3,"request_id":%q}`, step.command, id))
		if result := readIPC(t, decoder, "result", id); result["status"] != "succeeded" {
			t.Fatalf("%s: %v", id, result)
		}
		if player.Position() != step.position || player.IsPlaying() != step.playing {
			t.Fatalf("%s: position=%v playing=%v, want %v and %v", id, player.Position(), player.IsPlaying(), step.position, step.playing)
		}
	}
}

func TestIPCTrackPlaybackRejectsStaleOrInvalidRequests(t *testing.T) {
	m, conn, decoder := ipcModel(t)
	player := &mockPlayer{playing: true}
	mountPlayer(m, player)
	m.Audio.Duration = time.Minute
	m.activeGeneration = 4
	for i, command := range []string{
		`"type":"play_pause","track_id":3`,
		`"type":"seek_relative","track_id":3,"delta":15`,
		`"type":"seek_relative","delta":15`,
		`"type":"seek_relative","track_id":4`,
		`"type":"seek_relative","track_id":4,"delta":1e20`,
	} {
		id := fmt.Sprintf("invalid-%d", i)
		requestIPC(t, m, conn, fmt.Sprintf(`{%s,"request_id":%q}`, command, id))
		if result := readIPC(t, decoder, "result", id); result["status"] != "failed" {
			t.Errorf("%s was accepted: %v", command, result)
		}
	}
	if player.seekCalled || player.pauseCalled || player.playCalled {
		t.Fatal("invalid request affected the current track")
	}
}

func TestIPCSeekPushesUpdatedSnapshotImmediately(t *testing.T) {
	m, conn, decoder := ipcModel(t)
	readIPC(t, decoder, "state", "")
	mountPlayer(m, &mockPlayer{duration: time.Minute})
	m.Audio.Duration = time.Minute
	m.host.Publish(m.DesktopLyricsEnabled, true)
	readIPC(t, decoder, "state", "")
	requestIPC(t, m, conn, `{"type":"seek","request_id":"jump","position":15}`)
	readIPC(t, decoder, "result", "jump")
	state := readIPC(t, decoder, "state", "")["state"].(map[string]any)
	if state["position"] != 15.0 {
		t.Fatalf("stale seek snapshot: %v", state)
	}
}

func TestIPCSeekRejectsDurationOverflow(t *testing.T) {
	m, conn, decoder := ipcModel(t)
	mountPlayer(m, &mockPlayer{duration: time.Minute})
	requestIPC(t, m, conn, `{"type":"seek","request_id":"overflow","position":9223372036.854776}`)
	result := readIPC(t, decoder, "result", "overflow")
	if result["status"] != "failed" {
		t.Fatalf("overflow accepted: %v", result)
	}
}

// An engine transition may have finished while its subscriber is still
// processing an older event. A subsequent open must preserve that outcome.
func TestIPCOpenSettledBeforeNextRequest(t *testing.T) {
	for _, status := range []string{"succeeded", "failed"} {
		t.Run(status, func(t *testing.T) {
			m, conn, decoder := ipcModel(t)
			defer m.Close()
			path := filepath.Join(t.TempDir(), "first.wav")
			if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			request := func(id string) {
				raw, err := json.Marshal(ipc.Message{Type: "open", Path: path, RequestID: id})
				if err != nil {
					t.Fatal(err)
				}
				requestIPC(t, m, conn, string(raw))
			}
			request("first")
			readIPC(t, decoder, "result", "first")
			c := core(m)
			msg := &playback.Completion{Path: path, Generation: c.LoadID, Pending: c.Pending}
			if status == "failed" {
				msg.Err = errors.New("decode failed")
			} else {
				msg.Player = &mockPlayer{}
			}
			c.Pending.Deliver(msg.Player)
			delayed := c.Complete(msg)
			request("next")
			if got := readIPC(t, decoder, "result", "first")["status"]; got != status {
				t.Fatalf("completed open reported %v, want %s", got, status)
			}
			m.host.Observe(delayed)
			if got := readIPC(t, decoder, "result", "next")["status"]; got != "accepted" {
				t.Fatalf("next open reported %v", got)
			}
		})
	}
}

func TestLoadingTransitionAfterFastDecoderFailure(t *testing.T) {
	m, _, decoder := ipcModel(t)
	defer m.Close()
	readIPC(t, decoder, "state", "")
	c := core(m)
	loading := c.Submit(playback.Command{Kind: playback.Open, Path: "bad.wav"})
	failed := c.Complete(&playback.Completion{Generation: c.LoadID, Pending: c.Pending, Err: errors.New("bad data")})
	// The latest snapshot is already idle before either event reaches the host.
	m.host.Observe(loading)
	m.host.Observe(failed)
	for _, want := range []bool{true, false} {
		if got := readIPC(t, decoder, "state", "")["state"].(map[string]any)["loading"]; got != want {
			t.Fatalf("loading = %v, want %v", got, want)
		}
	}
}
