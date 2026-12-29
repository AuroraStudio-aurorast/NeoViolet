package mpd

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/mpd/wire"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

func TestSnapshots(t *testing.T) {
	p := &player{}
	for _, v := range []string{"", "-1", "nan", "Inf", "1e30"} {
		if seconds(v) != 0 {
			t.Fatal(v)
		}
	}
	p.update(map[string]string{"state": "play", "duration": "3", "elapsed": "1.5"}, nil)
	if !p.IsPlaying() || p.Position() < 1500*time.Millisecond || p.Duration() != 3*time.Second {
		t.Fatal(p.read())
	}
	p.update(map[string]string{"state": "stop", "songid": "4"}, nil)
	if ended, _ := p.PlaybackEnd(); ended || p.IsPlaying() {
		t.Fatal(p.read())
	}
	p.update(map[string]string{"state": "stop"}, nil)
	if ended, err := p.PlaybackEnd(); !ended || err != nil || p.Position() != p.Duration() {
		t.Fatal(p.read())
	}
	p.update(nil, errBusy)
	if ended, err := p.PlaybackEnd(); !ended || !errors.Is(err, errBusy) {
		t.Fatal(p.read())
	}
}

func TestInvalidTarget(t *testing.T) {
	if _, err := Factory(config.MPDConfig{}, "").Prepare(t.Context(), playback.Source{}, playback.Options{}); err == nil {
		t.Fatal("accepted invalid address")
	}
}

// Only opt in with a disposable daemon and an empty queue.
func TestDaemon(t *testing.T) {
	address, root := os.Getenv("TEST_MPD_ADDRESS"), os.Getenv("TEST_MPD_MUSIC_DIR")
	if os.Getenv("TEST_MPD") == "1" {
		address, root = startTestDaemon(t), ""
	}
	if address == "" {
		t.Skip("set TEST_MPD=1 to start a private daemon")
	}
	cfg := config.MPDConfig{Address: address, MusicDir: root, Partition: "default"}
	ctx := t.Context()
	client, err := wire.Dial(ctx, address, "", cfg.Partition)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	do := func(cmd string, args ...string) map[string]string {
		t.Helper()
		st, err := client.Do(ctx, cmd, args...)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	initial := do("status")
	if initial["playlistlength"] != "0" || !compatible(initial) {
		t.Fatal(errBusy)
	}
	factory := Factory(cfg, "")
	path, err := filepath.Abs("../../../testdata/test_wav_no_metadata.wav")
	if err != nil {
		t.Fatal(err)
	}
	open := func(src playback.Source) playback.Player {
		t.Helper()
		p, err := factory.Prepare(ctx, src, playback.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = p.Close() })
		return p
	}
	src := playback.Source{Path: path}
	a := open(src)
	s := playback.Session{Volume: 0.42}
	if err = s.Replace(a, playback.EffectsSettings{}); err != nil {
		t.Fatal(err)
	}
	if !a.IsPlaying() || a.Duration() != 3*time.Second || do("status")["volume"] != "42" {
		t.Fatal(do("status"))
	}
	outsider, err := Factory(cfg, "").Prepare(ctx, src, playback.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err = outsider.Play(); !errors.Is(err, errBusy) {
		t.Fatal("accepted occupied queue", err)
	}
	_ = outsider.Close()
	// Force a fresh authenticated connection while retaining the owned song.
	active := a.(*player)
	active.s.Lock()
	_ = active.client.Close()
	active.s.Unlock()
	a.Pause()
	if err = a.Seek(time.Second); err != nil || a.IsPlaying() || a.Position() < 900*time.Millisecond {
		t.Fatal(err, a.Position(), do("status"))
	}
	if err = a.Play(); err != nil {
		t.Fatal(err)
	}
	if cfg.MusicDir == "" {
		bad := open(playback.Source{Path: "bad.wav", Data: []byte("not an audio stream")})
		if err = s.Replace(bad, playback.EffectsSettings{}); err == nil || !a.IsPlaying() {
			t.Fatal("rollback", err, do("status"))
		}
		data, readErr := os.ReadFile("../../../testdata/test_wav_no_metadata.wav")
		if readErr != nil {
			t.Fatal(readErr)
		}
		src = playback.Source{Path: "stdin.wav", Data: data}
	}
	b := open(src)
	if err = s.Replace(b, playback.EffectsSettings{}); err != nil {
		t.Fatal(err)
	}
	if do("status")["playlistlength"] != "1" || !b.IsPlaying() {
		t.Fatal(do("status"))
	}
	if err = b.Seek(2500 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for {
		ended, problem := b.PlaybackEnd()
		if problem != nil {
			t.Fatal(problem)
		}
		if ended {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(do("status"))
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err = s.Rewind(); err != nil || b.IsPlaying() {
		t.Fatal("rewind", err, do("status"))
	}
	if err = b.Play(); err != nil || !b.IsPlaying() {
		t.Fatal(err, do("status"))
	}
	do("stop")
	deadline = time.Now().Add(3 * time.Second)
	for b.IsPlaying() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if ended, problem := b.PlaybackEnd(); ended || problem != nil || b.IsPlaying() {
		t.Fatal("external stop", ended, problem)
	}
	if err = b.Play(); err != nil {
		t.Fatal(err)
	}
	foreign := do("addid", b.(*player).track.URI)["Id"]
	if err = b.Seek(time.Second); !errors.Is(err, errBusy) {
		t.Fatal("modified queue accepted", err)
	}
	if do("playlistid", foreign)["Id"] != foreign {
		t.Fatal("foreign song removed")
	}
	do("deleteid", foreign)
	if err = b.Close(); err != nil {
		t.Fatal(err)
	}
	final := do("status")
	for _, k := range []string{"playlistlength", "volume", "single", "state"} {
		if final[k] != initial[k] {
			t.Fatalf("%s changed: %v", k, final)
		}
	}
}
