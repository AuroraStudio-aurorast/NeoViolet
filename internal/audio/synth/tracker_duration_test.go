package synth

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/gopxl/beep/v2"
	"github.com/gotracker/playback/format"
	"github.com/gotracker/playback/output"
	"github.com/gotracker/playback/player/machine"
	"github.com/gotracker/playback/player/machine/settings"
	"github.com/gotracker/playback/player/sampler"
	"github.com/gotracker/playback/song"
)

// tempoMOD builds the minimal module with a given number of orders and a set of
// speed (Fxx with x<0x20) and BPM (Fxx with x>=0x20) changes, so the duration
// walk has to follow both kinds of tempo effect.
func tempoMOD(orders int) []byte {
	mod := minimalMOD()
	if orders > 128 {
		orders = 128
	}
	mod[950] = byte(orders) // song length in orders
	for i := range 128 {
		mod[952+i] = 0 // every order plays pattern 0
	}
	changes := []struct {
		row  int
		parm byte
	}{{0, 0x06}, {4, 0x83}, {8, 0x03}, {12, 0x40}, {20, 0xF0}, {24, 0x7D}, {32, 0x02}, {40, 0xE6}}
	for _, c := range changes {
		off := minimalMODHeaderSize + (c.row*4)*4
		mod[off+2] |= 0x0F // effect column: F (set speed / set tempo)
		mod[off+3] = c.parm
	}
	return mod
}

// renderedDuration is the reference implementation: it renders every tick the
// way playback does and adds up the samples the engine produced. It is the
// definition of the duration the player used to report, so the metadata probe
// has to agree with it exactly.
func renderedDuration(t *testing.T, data []byte, ext string, rate beep.SampleRate) time.Duration {
	t.Helper()
	feats := trackerFeatures()
	songData, songFmt, err := format.LoadFromReader(formatKeyFromExt(ext), bytes.NewReader(data), feats)
	if err != nil {
		t.Fatalf("load module: %v", err)
	}
	var us settings.UserSettings
	_ = songFmt.ConvertFeaturesToSettings(&us, feats)
	mach, err := machine.NewMachine(songData, us)
	if err != nil {
		t.Fatalf("create machine: %v", err)
	}

	premix := make(chan *output.PremixData, 1)
	out := sampler.NewSampler(int(rate), 2, 1.0, func(p *output.PremixData) { premix <- p })

	totalSamples := 0
	for {
		err := mach.Tick(out)
		if errors.Is(err, song.ErrStopSong) {
			break
		}
		if err != nil {
			t.Fatalf("tick: %v", err)
		}
		totalSamples += (<-premix).SamplesLen
	}
	if totalSamples == 0 {
		return 0
	}
	return time.Duration(totalSamples) * time.Second / time.Duration(rate)
}

// TestGotrackerDurationMatchesRenderedPlayback pins the probe against the
// render-based reference across tempo changes and song lengths. Both must give
// the same sample count: a probe that drifts here would show a different song
// length than the player reports for the same file.
func TestGotrackerDurationMatchesRenderedPlayback(t *testing.T) {
	const rate = beep.SampleRate(44100)
	for _, orders := range []int{1, 8, 32} {
		data := tempoMOD(orders)
		want := renderedDuration(t, data, ".mod", rate)
		if want <= 0 {
			t.Fatalf("%d orders: reference duration = %v, want a positive duration", orders, want)
		}
		got, ok := GotrackerDuration(context.Background(), bytes.NewReader(data), ".mod", rate)
		if !ok {
			t.Fatalf("%d orders: GotrackerDuration() reported no duration", orders)
		}
		if got != want {
			t.Errorf("%d orders: GotrackerDuration() = %v, want %v (rendered)", orders, got, want)
		}
	}
}

// TestGotrackerDurationFollowsTempoEffects guards the case a naive walk gets
// wrong: with speed and BPM changes the module is much shorter than
// tickCount * initialTickDuration, so the probe has to track the tempo as it
// advances.
func TestGotrackerDurationFollowsTempoEffects(t *testing.T) {
	const rate = beep.SampleRate(44100)
	data := tempoMOD(8)
	got, ok := GotrackerDuration(context.Background(), bytes.NewReader(data), ".mod", rate)
	if !ok {
		t.Fatal("GotrackerDuration() reported no duration")
	}
	if want := renderedDuration(t, data, ".mod", rate); got != want {
		t.Fatalf("GotrackerDuration() = %v, want %v", got, want)
	}

	// The same song without any tempo effect is the naive estimate; the fixture
	// speeds the module up, so it must be shorter.
	plain := minimalMOD()
	plain[950] = 8
	for i := range 128 {
		plain[952+i] = 0
	}
	naive, ok := GotrackerDuration(context.Background(), bytes.NewReader(plain), ".mod", rate)
	if !ok {
		t.Fatal("GotrackerDuration() reported no duration for the plain module")
	}
	if got >= naive {
		t.Errorf("duration with speed changes = %v, want less than the %v without them", got, naive)
	}
}

// TestGotrackerDurationSkipsRendering makes the point of the probe: walking the
// sequence must cost far less than rendering it, otherwise the library scan
// gains nothing.
func TestGotrackerDurationSkipsRendering(t *testing.T) {
	const rate = beep.SampleRate(44100)
	const orders = 32
	data := tempoMOD(orders)

	start := time.Now()
	renderedDuration(t, data, ".mod", rate)
	renderCost := time.Since(start)

	start = time.Now()
	for range 5 {
		if _, ok := GotrackerDuration(context.Background(), bytes.NewReader(data), ".mod", rate); !ok {
			t.Fatal("GotrackerDuration() reported no duration")
		}
	}
	probeCost := time.Since(start) / 5

	if probeCost*10 > renderCost {
		t.Errorf("probe took %v per call, want at least 10x faster than the %v render", probeCost, renderCost)
	}
}

func TestGotrackerDurationRejectsInvalidData(t *testing.T) {
	const rate = beep.SampleRate(44100)
	cases := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"garbage", []byte("this is not a tracker module")},
		{"truncated header", minimalMOD()[:minimalMODHeaderSize]},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if d, ok := GotrackerDuration(context.Background(), bytes.NewReader(tc.data), ".mod", rate); ok {
				t.Errorf("GotrackerDuration() = %v, true; want false for unusable input", d)
			}
		})
	}
}

func TestGotrackerDurationStopsOnCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	data := tempoMOD(32)
	if _, ok := GotrackerDuration(ctx, bytes.NewReader(data), ".mod", beep.SampleRate(44100)); ok {
		t.Error("GotrackerDuration() reported a duration for a cancelled context")
	}
}

func TestGotrackerSupportsExtension(t *testing.T) {
	for _, ext := range []string{".mod", ".xm", ".s3m", ".it", ".MOD", ".It"} {
		if !GotrackerSupportsExtension(ext) {
			t.Errorf("GotrackerSupportsExtension(%q) = false, want true", ext)
		}
	}
	for _, ext := range []string{".mptm", ".stm", ".mo3", ".mid", ".wav", ""} {
		if GotrackerSupportsExtension(ext) {
			t.Errorf("GotrackerSupportsExtension(%q) = true, want false", ext)
		}
	}
}

// writeModuleFixture writes module bytes to a temporary file and returns the
// path, so the player can be opened from disk as it is in production.
func writeModuleFixture(t *testing.T, data []byte) string {
	t.Helper()
	return writeModuleBytes(t, filepath.Join(t.TempDir(), "fixture.mod"), data)
}

// TestNewTrackerPlayerDurationComesFromProbe keeps the player's reported length
// tied to the probe the library uses, so both surfaces show one number.
func TestNewTrackerPlayerDurationComesFromProbe(t *testing.T) {
	data := tempoMOD(4)
	path := writeModuleFixture(t, data)

	p, err := NewTrackerPlayer(path, ".mod", beep.SampleRate(44100))
	if err != nil {
		t.Fatalf("NewTrackerPlayer: %v", err)
	}
	t.Cleanup(func() { _ = p.Close() })

	want, ok := GotrackerDuration(context.Background(), bytes.NewReader(data), ".mod", beep.SampleRate(44100))
	if !ok {
		t.Fatal("GotrackerDuration() reported no duration")
	}
	if p.Duration() != want {
		t.Errorf("Duration() = %v, want %v", p.Duration(), want)
	}
}

// Playback still follows the engine when the duration walk has no estimate.
func TestTrackerPlayerPlaysWithUnknownDuration(t *testing.T) {
	path := writeModuleFixture(t, tempoMOD(1))
	p, err := NewTrackerPlayer(path, ".mod", beep.SampleRate(44100))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	p.duration = 0
	if err := p.Play(); err != nil {
		t.Fatal(err)
	}
	var samples [64][2]float64
	p.Stream(samples[:])
	if p.Position() <= 0 || !p.IsPlaying() {
		t.Fatal("unknown duration stopped playback before advancing")
	}
}
