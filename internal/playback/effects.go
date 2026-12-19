package playback

import (
	"fmt"
	"math"
)

// EffectsSettings is a session preset. Its zero value is transparent.
type EffectsSettings struct {
	Gains              [5]float64
	PreampDB, Pan      float64
	Mono, Swap, Bypass bool
}

// EffectsController is optional for Player implementations.
// Values are copied; callers never receive mutable objects in the audio chain.
type EffectsController interface {
	SetEffects(EffectsSettings) error
	Effects() EffectsSettings
	EffectsSampleRate() int
}

// Validate rejects invalid values before they reach coefficients or audio samples.
func (s EffectsSettings) Validate() error {
	for _, v := range s.Gains {
		if !finiteRange(v, -12, 12) {
			return fmt.Errorf("EQ gain must be finite and between -12 and 12 dB")
		}
	}
	if !finiteRange(s.PreampDB, -12, 0) {
		return fmt.Errorf("preamp must be finite and between -12 and 0 dB")
	}
	if !finiteRange(s.Pan, -1, 1) {
		return fmt.Errorf("pan must be finite and between -1 and 1")
	}
	return nil
}
func finiteRange(v, low, high float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= low && v <= high
}
