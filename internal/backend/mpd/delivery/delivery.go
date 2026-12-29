// Package delivery prepares a single media URI for an MPD daemon.
package delivery

import (
	"context"
	"errors"
	"image"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/format"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/pcm"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/render"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/media"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/media/metadata"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

// Track retains any backing storage until MPD has finished with URI.
type Track struct {
	URI, Title, Artist, Album string
	Cover                     image.Image
	close                     func() error
}

// Close stops serving the track and releases its private files.
func (t *Track) Close() error {
	if t.close == nil {
		return nil
	}
	return t.close()
}

func loopback(address string) bool {
	host, _, err := net.SplitHostPort(address)
	return err == nil && (strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback())
}

func resolved(path string) (string, error) {
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	return filepath.Abs(canonical)
}

// Prefer a shared library entry. Only Unix sockets allow arbitrary absolute paths.
func fileURI(path, musicDir string, socket bool) (string, error) {
	file, err := resolved(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(file)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("MPD input must be a regular file")
	}
	if strings.ContainsAny(file, "\r\n") {
		return "", errors.New("MPD paths cannot contain line breaks")
	}
	if musicDir != "" {
		root, err := resolved(musicDir)
		if err != nil {
			return "", err
		}
		if rel, err := filepath.Rel(root, file); err == nil && filepath.IsLocal(rel) && rel != "." {
			return filepath.ToSlash(rel), nil
		}
	}
	if socket {
		return file, nil
	}
	return "", nil
}

// Prepare uses ctx for loading only. A successful caller owns the returned
// track and must keep buffered input immutable until Close.
func Prepare(ctx context.Context, src playback.Source, opts playback.Options, address, musicDir string) (*Track, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	socket := strings.HasPrefix(address, "/")
	local := socket || loopback(address)
	t := &Track{}
	var err error
	if src.Data == nil && !audiourl.IsHTTP(src.Path) {
		t.URI, err = fileURI(src.Path, musicDir, socket)
		if err != nil {
			return nil, err
		}
	}
	if !local && t.URI == "" {
		return nil, errors.New("remote MPD requires a local file inside the configured shared music directory")
	}
	var input *media.Source
	if src.Data != nil {
		input, err = media.Buffer(src.Path, src.Data)
	} else {
		input, err = media.Open(ctx, src.Path)
	}
	if err != nil {
		return nil, err
	}

	ext := extension(input, src.Data)
	t.Title = input.Title
	if !input.Remote {
		tags := metadata.ReadFrom(input.Reader())
		if tags.Title != "" {
			t.Title = tags.Title
		}
		t.Artist, t.Album, t.Cover = tags.Artist, tags.Album, tags.Artwork
	}
	if err := ctx.Err(); err != nil {
		_ = input.Close()
		return nil, err
	}
	if ext == ".mid" || ext == ".midi" || (opts.TrackerBackend != "" && opts.TrackerBackend != "auto" && format.IsSyntheticFormat(ext)) {
		if !local || input.Remote {
			_ = input.Close()
			if input.Remote {
				return nil, errors.New("remote synthesis is unsupported")
			}
			return nil, errors.New("local synthesis requires a loopback MPD address or Unix socket")
		}
		wav, err := render.WAV(ctx, input, pcm.Options(opts), media.MaxBytes)
		if err != nil {
			return nil, err
		}
		return t.serve(ctx, wav.File(), nil, wav.Extension, wav.Close)
	}
	if t.URI != "" {
		_ = input.Close()
		return t, nil
	}
	return t.serve(ctx, input.File(), src.Data, ext, input.Close)
}

func extension(input *media.Source, data []byte) string {
	d := format.NewDecoder()
	var ext string
	if data != nil {
		ext, _ = d.DetectFormatFromBytes(data)
	} else {
		ext, _ = d.DetectFormatByMagic(input.File())
	}
	if ext != "" {
		return ext
	}
	if format.IsCandidate(input.Extension) {
		return input.Extension
	}
	return format.MIMETypeToExt(input.MIME)
}
