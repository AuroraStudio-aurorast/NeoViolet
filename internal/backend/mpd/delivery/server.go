package delivery

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

// serve takes ownership even on error. Each range request gets a separate
// cursor over the same open file or immutable buffer.
func (t *Track) serve(ctx context.Context, file *os.File, data []byte, ext string, release func() error) (*Track, error) {
	var source io.ReaderAt = bytes.NewReader(data)
	size := int64(len(data))
	if file != nil {
		info, err := file.Stat()
		if err != nil {
			_ = release()
			return nil, err
		}
		source, size = file, info.Size()
	}
	if err := ctx.Err(); err != nil {
		_ = release()
		return nil, err
	}
	var config net.ListenConfig
	listener, err := config.Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		_ = release()
		return nil, err
	}
	path := "/" + rand.Text() + ext
	var readers sync.RWMutex
	server := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != path || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
				http.NotFound(w, r)
				return
			}
			readers.RLock()
			defer readers.RUnlock()
			if source != nil {
				http.ServeContent(w, r, path, time.Time{}, io.NewSectionReader(source, 0, size))
			}
		}),
	}
	done := make(chan struct{})
	go func() { defer close(done); _ = server.Serve(listener) }()
	t.URI = "http://" + listener.Addr().String() + path
	t.close = sync.OnceValue(func() error {
		err := server.Close()
		<-done
		// Server.Close disconnects clients but does not wait for handlers.
		// Drain reads before handing borrowed stdin back to the caller.
		readers.Lock()
		source = nil
		readers.Unlock()
		return errors.Join(err, release())
	})
	return t, nil
}
