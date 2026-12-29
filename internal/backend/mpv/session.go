package mpv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

var (
	errFormat       = errors.New("mpv cannot decode this audio format")
	errDisconnected = fmt.Errorf("%w: mpv IPC disconnected", playback.ErrBackendUnavailable)
	errPlatform     = errors.New("the mpv backend requires macOS, Linux or Windows")
)

type transport interface {
	io.ReadWriteCloser
	SetWriteDeadline(time.Time) error
}

type message struct {
	Event     string          `json:"event"`
	Name      string          `json:"name"`
	Data      json.RawMessage `json:"data"`
	ID        int             `json:"request_id"`
	Error     string          `json:"error"`
	Reason    string          `json:"reason"`
	FileError string          `json:"file_error"`
}

// Each session owns one mpv process and one track. The reader never blocks
// on UI ticks, and a replaced process cannot publish into the next session.
type session struct {
	rate               int
	cmd                *exec.Cmd
	conn               transport
	ready              chan error
	done               chan struct{}
	replies            chan message
	send               sync.Mutex
	next               int
	mu                 sync.Mutex
	paused, ended      bool
	failure            error
	position, duration time.Duration
}

func start(ctx context.Context, executable string, args []string, path string) (*session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// #nosec G204,G702 -- executable is resolved by LookPath. Media is sent only via JSON.
	cmd := exec.Command(executable, args...)
	conn, err := launch(cmd)
	if err != nil {
		return nil, fmt.Errorf("%w: start mpv: %w", playback.ErrBackendUnavailable, err)
	}
	s := &session{cmd: cmd, conn: conn, paused: true, ready: make(chan error, 1), done: make(chan struct{}), replies: make(chan message, 1)}
	go s.read()
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := s.prepare(ctx, path); err != nil {
		s.close()
		if parent.Err() != nil {
			return nil, parent.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("%w: mpv startup timed out", playback.ErrBackendUnavailable)
		}
		return nil, err
	}
	return s, nil
}

func (s *session) prepare(ctx context.Context, path string) error {
	for i, name := range []string{"time-pos", "duration", "eof-reached"} {
		if _, err := s.command(ctx, "observe_property", i+1, name); err != nil {
			return fmt.Errorf("%w: mpv IPC setup: %w", playback.ErrBackendUnavailable, err)
		}
	}
	if _, err := s.command(ctx, "loadfile", path, "replace"); err != nil {
		return err
	}
	if err := s.waitReady(ctx); err != nil {
		return err
	}
	// loadfile only acknowledges the request. Confirm that paused preroll
	// has selected an audio decoder before handing the candidate to the UI.
	data, err := s.command(ctx, "get_property", "audio-params")
	if err != nil {
		return err
	}
	var params struct {
		Rate int `json:"samplerate"`
	}
	if json.Unmarshal(data, &params) != nil || params.Rate <= 0 {
		return errFormat
	}
	s.rate = params.Rate
	return nil
}

func (s *session) waitReady(ctx context.Context) error {
	select {
	case err := <-s.ready:
		return err
	case <-s.done:
		return errDisconnected
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *session) close() {
	_ = s.conn.Close()
	select {
	case <-s.done:
	case <-time.After(300 * time.Millisecond):
		_ = s.cmd.Process.Kill()
		<-s.done
	}
}

// Volume edits can arrive on every key repeat. Use a dedicated reply ID
// so the UI never waits for their acknowledgements or mistakes one for a seek.
const volumeID = -1

func (s *session) sendVolume(v float64) error {
	s.send.Lock()
	defer s.send.Unlock()
	return s.write(time.Now().Add(100*time.Millisecond), volumeID, []any{"set_property", "volume", v})
}

func (s *session) write(deadline time.Time, id int, args []any) error {
	if err := s.conn.SetWriteDeadline(deadline); err != nil {
		return errDisconnected
	}
	if err := json.NewEncoder(s.conn).Encode(map[string]any{"command": args, "request_id": id}); err != nil {
		return errDisconnected
	}
	return nil
}

func (s *session) command(ctx context.Context, args ...any) (json.RawMessage, error) {
	s.send.Lock()
	defer s.send.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.next++
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(500 * time.Millisecond)
	}
	if err := s.write(deadline, s.next, args); err != nil {
		return nil, err
	}
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	for {
		select {
		case m := <-s.replies:
			if m.ID != s.next {
				continue
			}
			if m.Error != "success" {
				return nil, fmt.Errorf("mpv %v: %s", args[0], m.Error)
			}
			return m.Data, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			_ = s.conn.Close()
			return nil, fmt.Errorf("%w: mpv command timed out", playback.ErrBackendUnavailable)
		case <-s.done:
			return nil, errDisconnected
		}
	}
}

func (s *session) read() {
	defer close(s.done)
	decoder := json.NewDecoder(s.conn)
	for {
		var m message
		if err := decoder.Decode(&m); err != nil {
			break
		}
		if m.ID == volumeID {
			if m.Error != "success" {
				s.fail(errors.New("mpv rejected volume change"))
			}
			continue
		}
		if m.ID != 0 {
			select {
			case s.replies <- m:
			default:
			}
			continue
		}
		s.event(m)
	}
	s.fail(errDisconnected)
	_ = s.conn.Close()
	_ = s.cmd.Wait()
}

func (s *session) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failure == nil {
		s.failure = err
	}
	select {
	case s.ready <- err:
	default:
	}
}

func (s *session) event(m message) {
	switch m.Event {
	case "playback-restart":
		select {
		case s.ready <- nil:
		default:
		}
	case "end-file":
		switch {
		case m.Reason == "error" && m.FileError == "audio output init failed":
			s.fail(fmt.Errorf("%w: mpv audio output init failed", playback.ErrBackendUnavailable))
		case m.Reason == "error" && formatFailure(m.FileError):
			s.fail(errFormat)
		case m.Reason == "eof":
			s.mu.Lock()
			s.ended = true
			s.mu.Unlock()
		default:
			s.fail(errors.New("mpv playback interrupted"))
		}
	case "property-change":
		if len(m.Data) == 0 {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		switch m.Name {
		case "time-pos", "duration":
			var seconds float64
			if json.Unmarshal(m.Data, &seconds) != nil || seconds < 0 {
				return
			}
			value := time.Duration(seconds * float64(time.Second))
			if m.Name == "duration" {
				s.duration = value
			} else {
				s.position = value
			}
		case "eof-reached":
			if string(m.Data) == "true" {
				s.ended = true
				s.paused = true
			}
		}
	}
}

// Only explicit decoder failures justify a second, rendered attempt.
func formatFailure(reason string) bool {
	switch reason {
	case "unrecognized file format", "no audio or video data played", "audio decoder init failed":
		return true
	default:
		return false
	}
}
