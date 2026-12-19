package audio

import (
	"image"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
)

// Path returns the path or URL of the currently loaded audio source.
func (p *Player) Path() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return audiourl.Redact(p.source.Name)
}

// Title returns the track title of the currently loaded audio source.
func (p *Player) Title() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.source.IsSynth() {
		return p.source.Synth.Title()
	}
	return p.source.Tags.Title
}

// Artist returns the artist name of the currently loaded audio source.
func (p *Player) Artist() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.source.IsSynth() {
		return p.source.Synth.Artist()
	}
	return p.source.Tags.Artist
}

// Album returns the album name of the currently loaded audio source.
func (p *Player) Album() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.source.Tags.Album
}

// CoverImage returns the embedded cover art of the loaded audio source, if any.
func (p *Player) CoverImage() image.Image {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.source.IsSynth() {
		return p.source.Synth.CoverImage()
	}
	return p.source.Tags.Artwork
}
