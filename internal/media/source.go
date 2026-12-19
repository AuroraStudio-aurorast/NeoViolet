// Package media owns input storage independently of decoding and audio output.
package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
)

// MaxBytes bounds both buffered stdin and the finite HTTP cache.
const MaxBytes = 500 << 20

// Source holds a local file, a downloaded file or borrowed bytes. Path and
// Title are display-safe. Only the HTTP request needs the raw signed URL.
// Call Close after all readers and subprocesses stop using the source.
type Source struct {
	Path, Title     string
	Extension, MIME string
	Remote          bool
	file            *os.File
	tempDir         string
	data            []byte
}

// Open acquires a local file or a complete HTTP download. Cancellation after
// a successful return does not invalidate the file.
func Open(ctx context.Context, path string) (*Source, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if audiourl.IsHTTP(path) {
		return openURL(ctx, path)
	}
	// #nosec G304,G703 -- path is a user-selected media file.
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open file: %w", err)
	}
	return &Source{file: f, Path: path, Extension: strings.ToLower(filepath.Ext(path))}, nil
}

// Buffer borrows data until Close. It never writes a temporary file unless
// a path-only decoder explicitly requests one.
func Buffer(name string, data []byte) (*Source, error) {
	if len(data) == 0 {
		return nil, errors.New("stdin is empty")
	}
	if len(data) > MaxBytes {
		return nil, errors.New("stdin input exceeds 500 MB limit")
	}
	name = audiourl.Redact(name)
	return &Source{Path: name, Title: name, data: data}, nil
}

// File is borrowed. It is nil for an in-memory input.
func (s *Source) File() *os.File { return s.file }

// ReadAt probes a header without moving the decoder cursor.
func (s *Source) ReadAt(dst []byte, offset int64) (int, error) {
	if s.file != nil {
		return s.file.ReadAt(dst, offset)
	}
	if s.data == nil {
		return 0, os.ErrClosed
	}
	return bytes.NewReader(s.data).ReadAt(dst, offset)
}

// Reader returns the file cursor or a fresh cursor over borrowed bytes.
func (s *Source) Reader() io.ReadSeeker {
	if s.file != nil {
		return s.file
	}
	return bytes.NewReader(s.data)
}

// Materialize gives a path-only decoder a file with the detected suffix.
func (s *Source) Materialize(ctx context.Context, ext string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.file != nil {
		return nil
	}
	if s.data == nil {
		return os.ErrClosed
	}
	tmp, err := newCache(ext)
	if err != nil {
		return err
	}
	for off := 0; off < len(s.data); {
		if err = ctx.Err(); err != nil {
			break
		}
		end := min(off+64*1024, len(s.data))
		if _, err = tmp.file.Write(s.data[off:end]); err != nil {
			break
		}
		off = end
	}
	if err == nil {
		_, err = tmp.file.Seek(0, io.SeekStart)
	}
	if err != nil {
		_ = tmp.Close()
		return err
	}
	s.file, s.tempDir, s.data = tmp.file, tmp.tempDir, nil
	return nil
}

// Close releases owned storage exactly once, including partially written files.
func (s *Source) Close() error {
	s.data = nil
	if s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	if s.tempDir != "" {
		// #nosec G703 -- this private directory was created by newCache.
		err = errors.Join(err, os.RemoveAll(s.tempDir))
		s.tempDir = ""
	}
	return err
}

// ReadStdin consumes and closes the CLI pipe once. Interactive input stays open.
func ReadStdin(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := os.Stdin.Stat()
	if err != nil {
		return nil, fmt.Errorf("failed to read stdin: %w", err)
	}
	if info.Mode()&os.ModeNamedPipe == 0 && info.Mode()&os.ModeCharDevice != 0 {
		return nil, errors.New("stdin is a terminal; pipe audio data or provide a file path")
	}
	input := os.Stdin
	if info.Mode()&os.ModeNamedPipe != 0 {
		input, err = interruptiblePipe(input)
		if err != nil {
			return nil, fmt.Errorf("prepare stdin pipe: %w", err)
		}
	}
	return readInput(ctx, input, MaxBytes)
}

func readInput(ctx context.Context, input io.ReadCloser, limit int64) ([]byte, error) {
	closed := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { _ = input.Close(); close(closed) })
	data, err := io.ReadAll(io.LimitReader(input, limit+1))
	if stop() {
		_ = input.Close()
	} else {
		<-closed
	}
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read stdin: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, errors.New("stdin input exceeds 500 MB limit")
	}
	return data, nil
}
