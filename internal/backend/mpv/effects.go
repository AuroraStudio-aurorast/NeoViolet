package mpv

import (
	"context"
	"fmt"
	"strings"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

func (p *player) Effects() playback.EffectsSettings { return p.effects }
func (p *player) EffectsSampleRate() int            { return p.session.rate }

func (p *player) SetEffects(cfg playback.EffectsSettings) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if cfg == p.effects {
		return nil
	}
	graph := filterGraph(cfg, p.session.rate)
	if graph != filterGraph(p.effects, p.session.rate) {
		if _, err := p.session.command(context.Background(), "af", "set", graph); err != nil {
			return err
		}
		// Paused preroll may already contain the entire track. Refill it
		// through the new filters before the first unpause.
		if !p.started {
			if err := p.Seek(p.Position()); err != nil {
				return err
			}
		}
	}
	p.effects = cfg
	return nil
}

// Only validated numbers enter the graph. Master volume belongs to mpv.
func filterGraph(cfg playback.EffectsSettings, rate int) string {
	if cfg.Bypass {
		return ""
	}
	var filters []string
	if cfg.PreampDB != 0 {
		filters = append(filters, fmt.Sprintf("volume=%gdB", cfg.PreampDB))
	}
	for i, freq := range playback.EffectFrequencies() {
		if cfg.Gains[i] != 0 && 2*freq < float64(rate) {
			filters = append(filters, fmt.Sprintf("equalizer=f=%g:t=q:w=1:g=%g", freq, cfg.Gains[i]))
		}
	}
	if cfg.Mono || cfg.Swap || cfg.Pan != 0 {
		// Fold to mono first, attenuate the opposite channel, then swap.
		left, right := 1-max(0, cfg.Pan), 1+min(0, cfg.Pan)
		l, r := fmt.Sprintf("%g*c0", left), fmt.Sprintf("%g*c1", right)
		if cfg.Mono {
			l = fmt.Sprintf("%g*c0+%g*c1", left/2, left/2)
			r = fmt.Sprintf("%g*c0+%g*c1", right/2, right/2)
		}
		if cfg.Swap {
			l, r = r, l
		}
		filters = append(filters, "pan=stereo|c0="+l+"|c1="+r)
	}
	if len(filters) == 0 {
		return ""
	}
	return "lavfi=[aformat=sample_fmts=fltp:channel_layouts=stereo," + strings.Join(filters, ",") + "]"
}
