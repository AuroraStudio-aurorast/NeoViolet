package audio

import (
	"context"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/pcm"
)

// PCMOptions configures device-independent synthesis.
type PCMOptions = pcm.Options

// PCMReader provides native-rate frames before output processing.
type PCMReader = pcm.Reader

// OpenPCM opens a file or HTTP(S) URL using the standalone PCM reader.
func OpenPCM(ctx context.Context, path string, opts PCMOptions) (*PCMReader, error) {
	return pcm.Open(ctx, path, opts)
}

// OpenPCMBytes borrows data until the returned reader is closed.
func OpenPCMBytes(ctx context.Context, data []byte, opts PCMOptions) (*PCMReader, error) {
	return pcm.OpenBytes(ctx, data, opts)
}
