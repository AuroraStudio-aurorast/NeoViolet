package audio

import (
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"

	"github.com/gopxl/beep/v2"
)

// EffectsSettings is the shared preset consumed by the local DSP.
type EffectsSettings = playback.EffectsSettings

// SetEffects prepares coefficients on the control thread and publishes one value
// under the speaker lock. Lock order remains Player.mu -> speaker; no callback
// acquires Player.mu, allocates buffers, or performs I/O.
func (p *Player) SetEffects(settings EffectsSettings) error {
	if err := settings.Validate(); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	preset := prepareEffects(settings, p.effectsSampleRateLocked())
	localSpeaker.lock()
	p.effectSettings = settings
	if p.processor != nil {
		p.processor.desired = preset
	}
	localSpeaker.unlock()
	return nil
}

// Effects returns the accepted session settings.
func (p *Player) Effects() EffectsSettings {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.effectSettings
}

// EffectsSampleRate reports the rate at which the output processor runs.
func (p *Player) EffectsSampleRate() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return int(p.effectsSampleRateLocked())
}
func (p *Player) effectsSampleRateLocked() beep.SampleRate {
	if p.source.Stream == nil && !p.source.IsSynth() {
		return 44100
	}
	if rate := localSpeaker.sampleRate(); rate > 0 {
		return rate
	}
	if rate := p.source.Rate(); rate > 0 {
		return rate
	}
	return 44100
}
