package media

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"
)

// Stream owns a private HTTP endpoint and the source behind it.
type Stream struct {
	URL   string
	close func() error
}

// Close waits for readers before releasing the source. It is safe to repeat.
func (s *Stream) Close() error { return s.close() }

// ServeLoopback consumes input even on failure. The opening context can be
// canceled after return. Close the stream after the player releases its URL.
func ServeLoopback(ctx context.Context, input *Source, ext string) (*Stream, error) {
	return serve(ctx, input, ext, "", netip.MustParseAddr("127.0.0.1"), netip.Addr{})
}

// ServeRenderer shares one acquired source with a specific LAN peer. Bind only
// the local interface used by its control connection, never a wildcard socket.
func ServeRenderer(ctx context.Context, input *Source, ext, contentType string, local, peer netip.Addr) (*Stream, error) {
	valid := func(ip netip.Addr) bool { return ip.Is4() && (ip.IsLoopback() || ip.IsPrivate()) }
	if !valid(local) || !valid(peer) || local.IsLoopback() != peer.IsLoopback() || contentType == "" || strings.ContainsAny(contentType, "\r\n") {
		if input != nil {
			_ = input.Close()
		}
		return nil, errors.New("invalid renderer route or content type")
	}
	return serve(ctx, input, ext, contentType, local, peer)
}

func serve(ctx context.Context, input *Source, ext, contentType string, local, peer netip.Addr) (*Stream, error) {
	if input == nil {
		return nil, os.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, input.Close())
	}
	size := int64(len(input.data))
	if input.file != nil {
		info, err := input.file.Stat()
		if err != nil {
			return nil, errors.Join(err, input.Close())
		}
		size = info.Size()
	} else if input.data == nil {
		return nil, os.ErrClosed
	}
	// Keep the URL independent of arbitrary paths, query strings and names.
	if len(ext) > 16 || !strings.HasPrefix(ext, ".") || strings.Trim(ext[1:], "abcdefghijklmnopqrstuvwxyz0123456789") != "" {
		ext = ""
	}
	var config net.ListenConfig
	listener, err := config.Listen(ctx, "tcp4", netip.AddrPortFrom(local, 0).String())
	if err != nil {
		return nil, errors.Join(err, input.Close())
	}
	path := "/" + rand.Text() + ext
	var readers sync.RWMutex
	var source io.ReaderAt = input
	server := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if peer.IsValid() {
				remote, err := netip.ParseAddrPort(r.RemoteAddr)
				if err != nil || remote.Addr() != peer {
					http.NotFound(w, r)
					return
				}
			}
			if r.URL.Path != path || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
				http.NotFound(w, r)
				return
			}
			readers.RLock()
			defer readers.RUnlock()
			if source != nil {
				if contentType != "" {
					w.Header().Set("Content-Type", contentType)
					w.Header().Set("Cache-Control", "private, no-store")
					w.Header().Set("transferMode.dlna.org", "Streaming")
				}
				http.ServeContent(w, r, path, time.Time{}, io.NewSectionReader(source, 0, size))
			}
		}),
	}
	done := make(chan struct{})
	go func() { defer close(done); _ = server.Serve(listener) }()
	stream := &Stream{URL: "http://" + listener.Addr().String() + path}
	stream.close = sync.OnceValue(func() error {
		err := server.Close()
		<-done
		// Server.Close disconnects clients but does not wait for handlers.
		// Drain reads before handing borrowed stdin back to the caller.
		readers.Lock()
		source = nil
		readers.Unlock()
		return errors.Join(err, input.Close())
	})
	return stream, nil
}
