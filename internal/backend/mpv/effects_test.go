package mpv

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

func TestMPVEffects(t *testing.T) {
	p := realPlayer(t)
	if err := p.OpenContext(t.Context(), filepath.Join("..", "..", "..", "testdata", "test_opus.opus")); err != nil {
		t.Fatal(err)
	}
	ctrl, ok := any(p).(playback.EffectsController)
	if !ok {
		t.Fatal("mpv does not accept session effects")
	}
	if ctrl.EffectsSampleRate() != 48000 {
		t.Fatalf("rate = %d", ctrl.EffectsSampleRate())
	}
	cfg := playback.EffectsSettings{PreampDB: -3, Gains: [5]float64{1, -2, 3, -4, 5}, Pan: .5, Mono: true, Swap: true}
	if err := ctrl.SetEffects(cfg); err != nil {
		t.Fatal(err)
	}
	if err := p.Play(); err != nil {
		t.Fatal(err)
	}
	until(t, func() bool { return p.Position() > 0 })
	filters := func() string {
		t.Helper()
		data, err := p.session.command(t.Context(), "get_property", "af")
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	got := filters()
	if strings.Count(got, "equalizer") != 5 || !strings.Contains(got, "pan=stereo") || !strings.Contains(got, "volume=-3dB") {
		t.Fatalf("unexpected filter chain: %s", got)
	}
	bad := cfg
	bad.Pan = math.NaN()
	if ctrl.SetEffects(bad) == nil || ctrl.Effects() != cfg || filters() != got {
		t.Fatal("invalid edit changed active filters")
	}
	cfg.Bypass = true
	if err := ctrl.SetEffects(cfg); err != nil {
		t.Fatal(err)
	}
	if filters() != "[]" {
		t.Fatal("bypass retained filters")
	}
	cfg.Bypass = false
	if err := ctrl.SetEffects(cfg); err != nil || filters() != got {
		t.Fatalf("restore failed: %v", err)
	}
	if err := ctrl.SetEffects(playback.EffectsSettings{}); err != nil || filters() != "[]" {
		t.Fatalf("reset failed: %v", err)
	}
}

func TestVolumeDoesNotWaitForReply(t *testing.T) {
	client, server := net.Pipe()
	defer func() { _ = client.Close(); _ = server.Close() }()
	s := &session{conn: client, paused: true}
	p := &player{session: s}
	done := make(chan struct{})
	go func() { p.SetVolume(.25); close(done) }()
	var msg struct {
		Command []any `json:"command"`
	}
	if err := json.NewDecoder(server).Decode(&msg); err != nil {
		t.Fatal(err)
	}
	if len(msg.Command) != 3 || msg.Command[1] != "volume" || msg.Command[2] != float64(25) {
		t.Fatalf("wrong volume command %v", msg)
	}
	select {
	case <-done:
	case <-time.After(250 * time.Millisecond):
		t.Fatal("volume change blocked waiting for reply")
	}
}

func TestMPVFirstBlockUsesPreset(t *testing.T) {
	p := realPlayer(t)
	path := filepath.Join(t.TempDir(), "render.pcm")
	p.args = append(p.args, "--ao=pcm", "--ao-pcm-waveheader=no", "--audio-format=s16", "--audio-channels=stereo", "--ao-pcm-file="+path)
	if err := p.OpenContext(t.Context(), "../../../testdata/test_wav_no_metadata.wav"); err != nil {
		t.Fatal(err)
	}
	if err := p.SetEffects(playback.EffectsSettings{Pan: 1, Swap: true}); err != nil {
		t.Fatal(err)
	}
	if err := p.Play(); err != nil {
		t.Fatal(err)
	}
	until(t, func() bool { info, err := os.Stat(path); return err == nil && info.Size() >= 4096 })
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	// #nosec G304 -- path is a test-owned PCM capture.
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var left, right float64
	for i := 0; i < 4096; i += 4 {
		// #nosec G115 -- reinterpret signed 16-bit PCM samples.
		l := int16(binary.LittleEndian.Uint16(b[i:]))
		// #nosec G115 -- reinterpret signed 16-bit PCM samples.
		r := int16(binary.LittleEndian.Uint16(b[i+2:]))
		left = max(left, math.Abs(float64(l)))
		right = max(right, math.Abs(float64(r)))
	}
	if left < 100 || right > 2 {
		t.Fatalf("first block ignored pan and swap: L=%v R=%v", left, right)
	}
}

func TestPresetRetainsPositionBeforeFirstPlay(t *testing.T) {
	p := realPlayer(t)
	if err := p.OpenContext(t.Context(), "../../../testdata/test_opus.opus"); err != nil {
		t.Fatal(err)
	}
	if err := p.Seek(time.Second); err != nil {
		t.Fatal(err)
	}
	if err := p.SetEffects(playback.EffectsSettings{PreampDB: -3}); err != nil {
		t.Fatal(err)
	}
	if pos := p.Position(); pos < 900*time.Millisecond || pos > 1100*time.Millisecond || p.IsPlaying() {
		t.Fatalf("paused edit changed position to %v", pos)
	}
}
