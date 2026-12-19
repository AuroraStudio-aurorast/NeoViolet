package media

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/logger"
)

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

func openURL(ctx context.Context, urlStr string) (*Source, error) {
	logger.Info("Opening remote audio", "url", audiourl.Redact(urlStr))

	u, ok := audiourl.Parse(urlStr)
	if !ok {
		return nil, errors.New("invalid HTTP(S) audio URL")
	}
	urlStr = u.String()

	ext := strings.ToLower(filepath.Ext(u.Path))

	client := newRemoteHTTPClient()
	defer client.CloseIdleConnections()
	// #nosec G704 -- the user explicitly chose this HTTP(S) audio URL for playback.
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return nil, &remoteRequestError{cause: err}
	}
	// #nosec G704 -- fetching a user-supplied remote audio URL is the core
	// feature of remote playback; the URL comes from the user's own input.
	resp, err := client.Do(request)
	if err != nil {
		// Wrapped redirect errors may contain a server's full Location URL.
		// Keep the cause for errors.Is/As, but never expose its text to logs/UI.
		return nil, &remoteRequestError{cause: err}
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	cache, err := downloadAudio(resp, MaxBytes)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		_ = cache.Close()
		return nil, err
	}
	cache.Remote = true
	cache.Path = audiourl.Redact(urlStr)
	cache.Title = u.Host + u.EscapedPath()
	if u.Path == "" {
		cache.Title += "/"
	}
	cache.Extension = ext
	cache.MIME = resp.Header.Get("Content-Type")
	return cache, nil
}
