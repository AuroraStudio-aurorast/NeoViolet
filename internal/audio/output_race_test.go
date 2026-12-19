package audio

import (
	"testing"
	"time"

	"github.com/gopxl/beep/v2"
)

func TestPlayerOutputSyntheticSpeakerRateSynchronization(t *testing.T) {
	outputMixer(t)
	started, release := make(chan struct{}), make(chan struct{})
	localSpeaker.init = func(beep.SampleRate, int) error {
		close(started)
		<-release
		return nil
	}
	initialized := make(chan error, 1)
	go func() { initialized <- localSpeaker.start(48000) }()
	<-started
	p := NewPlayer()
	p.SetTrackerBackend("gotracker")
	t.Cleanup(func() { _ = p.Close() })
	// A pending device start must not block opening another source.
	done := make(chan error, 1)
	go func() { done <- p.Open("synth/testdata/minimal.mod") }()
	select {
	case err := <-done:
		close(release)
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("preparation blocked on device initialization")
	}
	if err := <-initialized; err != nil {
		t.Fatal(err)
	}
	if got := p.Format().SampleRate; got != 44100 {
		t.Fatalf("prepared rate = %v", got)
	}
	if err := p.Play(); err != nil {
		t.Fatal(err)
	}
	if _, ok := p.playbackStream.(*beep.Resampler); !ok || p.EffectsSampleRate() != 48000 {
		t.Fatal("prepared synth did not adapt to 48 kHz output")
	}
	if err := p.Open("synth/testdata/minimal.mod"); err != nil {
		t.Fatal(err)
	}
	if got := p.Format().SampleRate; got != 48000 {
		t.Errorf("synth rate = %v, want initialized speaker rate 48000", got)
	}
}
