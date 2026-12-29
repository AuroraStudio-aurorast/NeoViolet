package audio

import (
	"context"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/internal/source"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/media"
)

// OpenReader opens audio from an in-memory byte buffer (e.g. from stdin).
// name is a display label (e.g. "stdin") shown in the UI.
// For formats that require a file path (APE, MIDI, tracker), the data is
// transparently written to a temporary file and opened via the normal Open path.
func (p *Player) OpenReader(name string, data []byte) error {
	return p.OpenReaderContext(context.Background(), name, data)
}

// OpenReaderContext prepares buffered input on behalf of a cancellable load.
func (p *Player) OpenReaderContext(ctx context.Context, name string, data []byte) error {
	return p.replaceSource(ctx, func(s *source.Source, ctx context.Context) error { return s.OpenBytes(ctx, name, data) })
}

// OpenMedia takes ownership of an already acquired source, including on failure.
func (p *Player) OpenMedia(ctx context.Context, input *media.Source) error {
	return p.replaceSource(ctx, func(s *source.Source, ctx context.Context) error { return s.OpenInput(ctx, input) })
}
