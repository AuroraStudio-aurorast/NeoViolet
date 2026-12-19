package audio

import (
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"

	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/speaker"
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
	speaker.Lock()
	p.effectSettings = settings
	if p.processor != nil {
		p.processor.desired = preset
	}
	speaker.Unlock()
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
	if p.streamer == nil && !p.isSynthActive() {
		return 44100
	}
	if rate := localSpeaker.sampleRate(); rate > 0 {
		return rate
	}
	if rate := p.sourceRate(); rate > 0 {
		return rate
	}
	return 44100
}
