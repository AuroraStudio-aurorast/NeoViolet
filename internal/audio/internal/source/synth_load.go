package source

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/format"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/soundfont"
	"github.com/gopxl/beep/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/synth"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/logger"
)

// gotrackerSupports reports whether the built-in tracker engine may be handed
// this file; a nil error means it may. The engine decodes MOD/XM/IT/S3M only,
// and the format detector reports other IT-family containers as ".it" because
// they carry the IT magic — an MPTM module reached the engine's IT loader that
// way and made it panic inside its instrument loader. The file's own extension
// is therefore what decides here. Only tracker formats outside those four are
// refused; a nameless or unrelated extension is left to the engine, which
// reports it as unsupported on its own.
func gotrackerSupports(path string) error {
	ext := strings.ToLower(filepath.Ext(path))
	if !format.RequiresOpenMPT(ext) {
		return nil
	}
	return fmt.Errorf("%s needs libopenmpt: the built-in tracker engine decodes MOD, XM, IT and S3M only", strings.ToUpper(ext))
}

const defaultSynthRate = 44100

func (p *Source) openSynthetic(path, ext string) error {
	logger.Info("Opening synthetic", "path", path, "ext", ext)

	sr := p.SynthRate
	if sr == 0 {
		sr = defaultSynthRate
	}

	switch ext {
	case ".mid", ".midi":
		return p.openMIDISynth(path, sr)
	default:
		// All tracker formats (MOD, XM, S3M, IT, and OpenMPT-only
		// formats like MPTM) route through openTrackerSynth — it tries
		// OpenMPT first, then falls back to gotracker.
		// Release the SoundFont cache — it is only needed for MIDI playback.
		p.CachedSF = nil
		p.CachedSFPath = ""
		return p.openTrackerSynth(path, ext, sr)
	}
}

func (p *Source) openMIDISynth(path string, sr beep.SampleRate) error {
	if p.SoundfontPath == "" {
		return fmt.Errorf("soundfont_path not configured for MIDI playback")
	}

	var cachedSF *soundfont.SoundFont
	if p.CachedSF != nil && p.CachedSFPath == p.SoundfontPath {
		cachedSF = p.CachedSF
	}

	mp, sf, err := synth.NewMidiPlayer(path, p.SoundfontPath, cachedSF, sr)
	if err != nil {
		return err
	}
	p.CachedSF = sf
	p.CachedSFPath = p.SoundfontPath

	mp.SetTitle(filepath.Base(path))
	mp.SetArtist("MIDI")
	mp.SetVolume(1)

	p.Synth = mp

	return nil
}

func (p *Source) openTrackerSynth(path, ext string, sr beep.SampleRate) error {
	var ctrl synth.Controller
	var err error

	backend := p.TrackerBackend
	if backend == "" {
		backend = "auto"
	}

	switch backend {
	case "gotracker":
		if err := gotrackerSupports(path); err != nil {
			return err
		}
		ctrl, err = synth.NewTrackerPlayer(path, ext, sr)
	default:
		// Try OpenMPT first, then fall back to gotracker.
		ctrl, err = synth.NewOpenmptPlayer(path, sr)
		if err != nil {
			logger.Info("openmpt unavailable, falling back to gotracker", "err", err)
			if gateErr := gotrackerSupports(path); gateErr != nil {
				return gateErr
			}
			ctrl, err = synth.NewTrackerPlayer(path, ext, sr)
		}
	}

	if err != nil {
		return err
	}

	ctrl.SetVolume(1)

	p.Synth = ctrl

	return nil
}
