package audio

import (
	"context"
	"fmt"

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
	return p.replaceSource(ctx, func(s *decodedSource, ctx context.Context) error { return s.openBytes(ctx, name, data) })
}

func (p *decodedSource) openBytes(ctx context.Context, name string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	input, err := media.Buffer(name, data)
	if err != nil {
		return err
	}
	ext, err := p.decoder.DetectFormatFromBytes(data)
	if err != nil {
		_ = input.Close()
		return fmt.Errorf("stdin: %w", err)
	}
	return p.openInput(ctx, input, ext, data)
}
