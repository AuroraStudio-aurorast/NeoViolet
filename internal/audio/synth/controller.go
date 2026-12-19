package synth

import (
	"image"
	"time"

	"github.com/gopxl/beep/v2"
)

// Streamer wraps a beep.Streamer with its output format.
type Streamer interface {
	beep.Streamer
	// StreamPCM excludes the silence added to keep live callbacks running.
	StreamPCM([][2]float64) (int, bool)
	Format() beep.Format
}

// Controller is the playback interface implemented by synth backends.
type Controller interface {
	Play() error
	Pause()
	Stop()
	Seek(time.Duration) error
	SetVolume(float64)
	Volume() float64
	Duration() time.Duration
	Position() time.Duration
	Close() error
	Title() string
	Artist() string
	CoverImage() image.Image
	Streamer() Streamer
}
