package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestLoopbackParallelRanges(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789abcdef"), 2048)
	src, err := Buffer("private-name", data)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	stream, err := ServeLoopback(ctx, src, ".wav?token=private")
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stream.Close() })
	if !strings.HasPrefix(stream.URL, "http://127.0.0.1:") || strings.ContainsAny(stream.URL, "?&") || strings.Contains(stream.URL, "private") {
		t.Fatal("unsafe URL")
	}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			start := i * 701
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, stream.URL, nil)
			if err != nil {
				t.Error(err)
				return
			}
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, start+1023))
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = resp.Body.Close() }()
			b, err := io.ReadAll(resp.Body)
			if err != nil || resp.StatusCode != http.StatusPartialContent || !bytes.Equal(b, data[start:start+1024]) {
				t.Errorf("range %d: %d %v", start, resp.StatusCode, err)
			}
		})
	}
	wg.Wait()
	for _, method := range []string{http.MethodHead, http.MethodPost} {
		req, err := http.NewRequestWithContext(t.Context(), method, stream.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if method == http.MethodHead && (resp.StatusCode != 200 || resp.ContentLength != int64(len(data))) || method == http.MethodPost && resp.StatusCode != 404 {
			t.Fatalf("%s: %s", method, resp.Status)
		}
	}
	for range 4 {
		wg.Go(func() {
			if err := stream.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if _, err := src.ReadAt(make([]byte, 1), 0); !errors.Is(err, os.ErrClosed) {
		t.Fatal("stream retained source")
	}
}

func TestCanceledLoopbackReleasesCache(t *testing.T) {
	input, err := NewWAV()
	if err != nil {
		t.Fatal(err)
	}
	path := input.File().Name()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if stream, err := ServeLoopback(ctx, input, ".wav"); stream != nil || !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cache survived canceled open")
	}
}
