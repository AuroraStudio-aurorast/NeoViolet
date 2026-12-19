package audio

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/format"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/logger"
)

// Remote audio is cached as a finite file, matching the stdin size limit.
const maxRemoteAudioSize int64 = 500 * 1024 * 1024

func newRemoteHTTPClient() *http.Client {
	transport, ok := http.DefaultTransport.(*http.Transport)
	if ok {
		transport = transport.Clone()
	} else {
		transport = &http.Transport{}
	}
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dialer.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &remoteConn{Conn: conn, idle: 30 * time.Second}, nil
	}
	transport.TLSHandshakeTimeout = 15 * time.Second
	transport.ResponseHeaderTimeout = 30 * time.Second
	transport.ExpectContinueTimeout = 1 * time.Second
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// Keep the default redirect limit, but never forward the previous URL.
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			req.Header.Del("Referer")
			return nil
		},
	}
}

// remoteConn bounds a stalled read without imposing a total download deadline.
type remoteConn struct {
	net.Conn
	idle time.Duration
}

func (c *remoteConn) Read(buf []byte) (int, error) {
	if err := c.SetReadDeadline(time.Now().Add(c.idle)); err != nil {
		return 0, err
	}
	return c.Conn.Read(buf)
}

func (p *Player) cancelRemote() {
	p.remoteMu.Lock()
	cancel := p.remoteCancel
	p.remoteCancel = nil
	p.remoteMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

type remoteRequestError struct{ cause error }

func (e *remoteRequestError) Error() string {
	if errors.Is(e.cause, context.Canceled) {
		return "HTTP GET cancelled"
	}
	var timeout net.Error
	if errors.As(e.cause, &timeout) && timeout.Timeout() {
		return "HTTP GET timed out"
	}
	return "HTTP GET failed; check the URL, connection, TLS or redirects"
}
func (e *remoteRequestError) Unwrap() error { return e.cause }

func (p *Player) openURL(ctx context.Context, urlStr string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	logger.Info("Opening remote audio", "url", audiourl.Redact(urlStr))

	u, ok := audiourl.Parse(urlStr)
	if !ok {
		return errors.New("invalid HTTP(S) audio URL")
	}
	urlStr = u.String()

	ext := strings.ToLower(filepath.Ext(u.Path))

	ctx, cancel := context.WithCancel(ctx)
	p.remoteMu.Lock()
	p.remoteCancel = cancel
	p.remoteMu.Unlock()
	defer p.cancelRemote()
	client := newRemoteHTTPClient()
	defer client.CloseIdleConnections()
	// #nosec G704 -- the user explicitly chose this HTTP(S) audio URL for playback.
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return &remoteRequestError{cause: err}
	}
	// #nosec G704 -- fetching a user-supplied remote audio URL is the core
	// feature of remote playback; the URL comes from the user's own input.
	resp, err := client.Do(request)
	if err != nil {
		// Wrapped redirect errors may contain a server's full Location URL.
		// Keep the cause for errors.Is/As, but never expose its text to logs/UI.
		return &remoteRequestError{cause: err}
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	if !format.IsSupportedExt(ext) {
		ext = format.MIMETypeToExt(resp.Header.Get("Content-Type"))
	}
	if isSyntheticFormat(ext) {
		_ = resp.Body.Close()
		return fmt.Errorf("remote playback of %s format is not supported", ext)
	}

	// Release the previous track before opening the next one.
	_ = p.closeStreamer()

	cache, err := downloadAudio(resp, maxRemoteAudioSize)
	if err != nil {
		return err
	}
	defer func() {
		if cache != nil {
			_ = cache.Close()
		}
	}()

	detected, detectErr := p.decoder.DetectFormatByMagic(cache.file)
	if detectErr == nil {
		ext = detected
	}
	if isSyntheticFormat(ext) {
		return fmt.Errorf("remote playback of %s format is not supported", ext)
	}
	if ext == "" {
		return fmt.Errorf("cannot detect remote audio format")
	}
	streamer, format, err := p.decoder.DecodeCachedAudio(ctx, cache.file, ext)
	if err != nil {
		return err
	}

	if err := ensureSpeakerInit(format.SampleRate); err != nil {
		_ = streamer.Close()
		return fmt.Errorf("speaker init failed: %w", err)
	}

	if err := ctx.Err(); err != nil {
		_ = streamer.Close()
		return err
	}

	logger.Info("Remote audio opened", "url", audiourl.Redact(urlStr), "format", format.SampleRate)

	p.setupStreamer(streamer, format, cache, urlStr)
	cache = nil // The player now owns the file.

	p.title = u.Host + u.EscapedPath()
	if u.Path == "" {
		p.title += "/"
	}
	p.artist = ""
	return nil
}
