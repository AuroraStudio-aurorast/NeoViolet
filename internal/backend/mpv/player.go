// Package mpv provides single-track playback using a user-installed mpv.
package mpv

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/format"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/pcm"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/media"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/media/metadata"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

// Factory resolves the optional executable only when the backend is requested.
func Factory() (playback.PlayerFactory, error) {
	if !supported {
		return nil, errPlatform
	}
	path, err := exec.LookPath(executableName)
	if err != nil {
		return nil, fmt.Errorf("mpv backend unavailable: %w", err)
	}
	return func(opts playback.Options) playback.LoadablePlayer {
		return &player{executable: path, options: pcm.Options(opts),
			args: []string{"--no-config", "--no-terminal", "--no-video", "--idle=yes", "--pause", "--keep-open=yes",
				"--load-scripts=no", "--ytdl=no", "--autoload-files=no", "--access-references=no", "--resume-playback=no",
				"--input-media-keys=no"}}
	}, nil
}

// player is owned first by the loading worker, then by the playback session.
type player struct {
	executable string
	args       []string
	options    pcm.Options
	effects    playback.EffectsSettings
	started    bool
	path       string
	tags       metadata.Info
	input      *media.Source
	delivery   *renderedWAV
	session    *session
}

func (p *player) Path() string            { return p.path }
func (p *player) Title() string           { return p.tags.Title }
func (p *player) Artist() string          { return p.tags.Artist }
func (p *player) Album() string           { return p.tags.Album }
func (p *player) CoverImage() image.Image { return p.tags.Artwork }

// OpenContext respects explicit synthesis choices. Online media stays
// under NeoViolet's download limits and never exposes a URL to mpv.
func (p *player) OpenContext(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Opening a FIFO can block indefinitely, even with a canceled context.
	if !audiourl.IsHTTP(path) {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("expected a regular audio file")
		}
	}
	input, err := media.Open(ctx, path)
	if err != nil {
		return err
	}
	if input.Remote {
		if ext := format.DetectSource(input); format.IsSyntheticFormat(ext) {
			_ = input.Close()
			return fmt.Errorf("remote playback of %s format is not supported", ext)
		}
		p.tags.Title = input.Title
	}
	return p.open(ctx, input, input.Remote)
}

func (p *player) OpenReaderContext(ctx context.Context, name string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	input, err := media.Buffer(name, data)
	if err != nil {
		return err
	}
	if err := input.Materialize(ctx, format.DetectSource(input)); err != nil {
		_ = input.Close()
		return err
	}
	return p.open(ctx, input, true)
}

// open takes ownership. Only pass an absolute file path to mpv and forbid
// nested protocols for downloaded and piped media.
func (p *player) open(ctx context.Context, input *media.Source, buffered bool) error {
	p.path = input.Path
	if !input.Remote {
		p.tags = metadata.ReadFrom(input.Reader())
		if p.tags.Title == "" {
			p.tags.Title = input.Title
		}
	}
	path, err := filepath.Abs(input.File().Name())
	if err != nil {
		_ = input.Close()
		return err
	}
	// A native decoder cannot apply NeoViolet's SoundFont or tracker
	// selection. Keep the default native-first path for all other sources.
	if !input.Remote && p.useLocalSynth(format.DetectSource(input)) {
		return p.render(ctx, input)
	}
	args := p.args
	if buffered {
		args = append([]string{"--demuxer-lavf-o=protocol_whitelist=none"}, args...)
	}
	s, err := start(ctx, p.executable, args, path)
	if err == nil {
		p.session, p.input = s, input
		return nil
	}
	if errors.Is(err, playback.ErrBackendUnavailable) {
		p.input = input
		return err
	}
	if !errors.Is(err, errFormat) {
		_ = input.Close()
		return err
	}
	return p.render(ctx, input)
}

func (p *player) useLocalSynth(ext string) bool {
	if ext == ".mid" || ext == ".midi" {
		return p.options.SoundfontPath != ""
	}
	return p.options.TrackerBackend != "" && p.options.TrackerBackend != "auto" && format.IsSyntheticFormat(ext)
}

func (p *player) render(ctx context.Context, input *media.Source) error {
	// Keep the original source's remote limits and reuse the download.
	r, err := pcm.OpenSource(ctx, input, p.options)
	if err != nil {
		return fmt.Errorf("mpv compatibility decode: %w", err)
	}
	d, err := prepareWAV(ctx, r)
	_ = r.Close()
	if err != nil {
		return err
	}
	d.Source.Path, d.Source.Title, d.Source.Remote = p.path, p.tags.Title, input.Remote
	p.session, err = start(ctx, p.executable, p.args, d.Path())
	if errors.Is(err, playback.ErrBackendUnavailable) {
		p.delivery = d
		return err
	}
	if err != nil {
		_ = d.Close()
		return err
	}
	p.delivery = d
	return nil
}

// DetachInput transfers the acquired audio after a process failure. The
// replacement can reuse a signed download, stdin or a fully rendered WAV.
func (p *player) DetachInput() *media.Source {
	if d := p.delivery; d != nil {
		p.delivery = nil
		return d.Source
	}
	input := p.input
	p.input = nil
	return input
}

func (p *player) Close() error {
	if p.session != nil {
		p.session.close()
	}
	if p.input != nil {
		return p.input.Close()
	}
	if p.delivery != nil {
		return p.delivery.Close()
	}
	return nil
}

func (p *player) Play() error {
	s := p.session
	if ended, err := p.PlaybackEnd(); err != nil {
		return err
	} else if ended {
		if err := p.Seek(0); err != nil {
			return err
		}
	}
	if _, err := s.command(context.Background(), "set_property", "pause", false); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paused = false
	p.started = true
	return s.failure
}

func (p *player) Pause() {
	s := p.session
	if _, err := s.command(context.Background(), "set_property", "pause", true); err != nil {
		s.fail(err)
		return
	}
	s.mu.Lock()
	s.paused = true
	s.mu.Unlock()
}

func (p *player) Seek(pos time.Duration) error {
	s := p.session
	pos = max(0, pos)
	// An acknowledged seek may still leave unfiltered preroll queued. Wait
	// for the replacement buffer before the first Play can release it.
	if !p.started {
		select {
		case err := <-s.ready:
			if err != nil {
				return err
			}
		default:
		}
	}
	if _, err := s.command(context.Background(), "seek", pos.Seconds(), "absolute+exact"); err != nil {
		return err
	}
	if !p.started {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		if err := s.waitReady(ctx); err != nil {
			return fmt.Errorf("mpv preroll: %w", err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.position = pos
	s.ended = false
	return s.failure
}

func (p *player) SetVolume(v float64) {
	if err := p.session.sendVolume(100 * min(1, max(0, v))); err != nil {
		p.session.fail(err)
	}
}

func (p *player) IsPlaying() bool {
	s := p.session
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.paused && !s.ended && s.failure == nil
}

func (p *player) Position() time.Duration {
	s := p.session
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.position
}

func (p *player) Duration() time.Duration {
	s := p.session
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.duration
}

func (p *player) PlaybackEnd() (bool, error) {
	s := p.session
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ended || s.failure != nil, s.failure
}
