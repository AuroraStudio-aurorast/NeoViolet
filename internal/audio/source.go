package audio

import "github.com/gopxl/beep/v2"

// startPCM returns the native-rate stream before output resampling, effects
// and volume. The player retains ownership. Call with exclusive access to
// the source, including any existing speaker callback.
func (p *Player) startPCM() (beep.Streamer, error) {
	if p.isSynthActive() {
		if err := p.synthCtrl.Play(); err != nil {
			return nil, err
		}
		return p.synthCtrl.Streamer(), nil
	}
	return p.streamer, nil
}

func (p *Player) sourceRate() beep.SampleRate {
	if p.isSynthActive() {
		return p.synthCtrl.Streamer().Format().SampleRate
	}
	return p.format.SampleRate
}
