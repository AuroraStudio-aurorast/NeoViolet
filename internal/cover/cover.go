// Package cover extracts embedded cover art from audio files.
package cover

import (
	"errors"
	"image"
	"io"
	"os"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/media/metadata"
)

// ExtractFromFile opens path and decodes the embedded artwork.
func ExtractFromFile(path string) (image.Image, error) {
	// #nosec G304,G703 -- path is a user-selected audio file.
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return ExtractFromReader(f)
}

// ExtractFromReader reads artwork without taking ownership of r.
func ExtractFromReader(r io.ReadSeeker) (image.Image, error) {
	if art := metadata.ReadFrom(r).Artwork; art != nil {
		return art, nil
	}
	return nil, errors.New("cover: no cover art found")
}
