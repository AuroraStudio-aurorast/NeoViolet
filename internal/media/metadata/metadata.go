// Package metadata reads text and artwork without opening a decoder or output.
package metadata

import (
	"bytes"
	"image"
	_ "image/jpeg" // register embedded JPEG covers
	_ "image/png"  // register embedded PNG covers
	"io"
	"os"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/media"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/media/metadata/apetag"
	"github.com/dhowden/tag"
)

// Text is also used by the library's bounded, artwork-free header probes.
type Text struct{ Title, Artist, Album string }

// Info holds best-effort playback metadata. Missing fields are zero.
type Info struct {
	Text
	Artwork image.Image
}

// ForSource reads local tags and retains the safe display title for remote
// inputs. It borrows the source and can move the local file cursor.
func ForSource(input *media.Source) Info {
	var info Info
	if !input.Remote {
		info = ReadFrom(input.Reader())
	}
	if info.Title == "" {
		info.Title = input.Title
	}
	return info
}

// Read opens a separate cursor so the playback decoder's position is untouched.
func Read(path string) Info {
	// #nosec G304,G703 -- path is a user-selected audio file.
	f, err := os.Open(path)
	if err != nil {
		return Info{}
	}
	defer func() { _ = f.Close() }()
	return ReadFrom(f)
}

// ReadBytes reads playback metadata from an in-memory buffer.
func ReadBytes(data []byte) Info { return ReadFrom(bytes.NewReader(data)) }

// ReadFrom reads from the beginning of r, leaving ownership with the caller.
// Check APEv2 independently when the primary tags lack a title or a picture.
func ReadFrom(r io.ReadSeeker) (info Info) {
	if m, err := tag.ReadFrom(r); err == nil {
		info.Text = Text{m.Title(), m.Artist(), m.Album()}
		if p := m.Picture(); p != nil {
			info.Artwork = decodeArtwork(p.Data)
		}
	}
	if info.Title != "" && info.Artwork != nil {
		return info
	}
	if m, err := apetag.Parse(r); err == nil {
		if info.Title == "" && m.Title != "" {
			info.Text = Text{m.Title, m.Artist, m.Album}
		}
		if info.Artwork == nil {
			info.Artwork = decodeArtwork(m.CoverData)
		}
	}
	return info
}

func decodeArtwork(data []byte) image.Image {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	// A tiny compressed image can otherwise allocate a very large pixel buffer.
	if err != nil || cfg.Height <= 0 || cfg.Width <= 0 || cfg.Width > (16<<20)/cfg.Height {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return img
}
