package media

import (
	"fmt"
	"io"
	"net/http"
	"os"
)

// The request context cancels body reads. Playback owns only the finished file.
func downloadAudio(resp *http.Response, limit int64) (*Source, error) {
	defer func() { _ = resp.Body.Close() }()
	if resp.ContentLength > limit {
		return nil, fmt.Errorf("remote audio exceeds %d byte cache limit", limit)
	}
	cache, err := newCache(".tmp")
	if err != nil {
		return nil, err
	}
	if err := copyAudio(cache.file, resp.Body, limit); err != nil {
		_ = cache.Close()
		return nil, err
	}
	return cache, nil
}

func copyAudio(file *os.File, body io.Reader, limit int64) error {
	n, err := io.Copy(file, io.LimitReader(body, limit))
	if err != nil {
		return fmt.Errorf("download remote audio: %w", err)
	}
	if n == limit {
		var extra [1]byte
		if _, err := io.ReadFull(body, extra[:]); err == nil {
			return fmt.Errorf("remote audio exceeds %d byte cache limit", limit)
		} else if err != io.EOF {
			return fmt.Errorf("download remote audio: %w", err)
		}
	}
	_, err = file.Seek(0, io.SeekStart)
	return err
}

// NewWAV reserves a private, seekable file for rendered audio. Its owner
// must close the source after the final reader releases the file.
func NewWAV() (*Source, error) { return newCache(".wav") }

func newCache(ext string) (*Source, error) {
	dir, err := os.MkdirTemp("", "neoviolet-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	file, err := os.CreateTemp(dir, "cache-*"+ext)
	if err != nil {
		_ = os.Remove(dir)
		return nil, fmt.Errorf("create temp cache: %w", err)
	}
	return &Source{file: file, tempDir: dir}, nil
}
