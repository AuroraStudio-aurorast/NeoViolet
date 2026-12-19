package audio

import (
	"fmt"
	"io"
	"net/http"
	"os"
)

type remoteCache struct {
	file    *os.File
	tempDir string
}

func (c *remoteCache) Close() error {
	_ = c.file.Close()
	// #nosec G703 -- tempDir is private and created by MkdirTemp below.
	return os.RemoveAll(c.tempDir)
}

// The request context cancels body reads. Playback owns only the finished file.
func downloadAudio(resp *http.Response, limit int64) (*remoteCache, error) {
	defer func() { _ = resp.Body.Close() }()
	if resp.ContentLength > limit {
		return nil, fmt.Errorf("remote audio exceeds %d byte cache limit", limit)
	}
	dir, err := os.MkdirTemp("", "neoviolet-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	file, err := os.CreateTemp(dir, "cache-*.tmp")
	if err != nil {
		_ = os.Remove(dir)
		return nil, fmt.Errorf("create temp cache: %w", err)
	}
	cache := &remoteCache{file: file, tempDir: dir}
	if err := copyAudio(file, resp.Body, limit); err != nil {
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
