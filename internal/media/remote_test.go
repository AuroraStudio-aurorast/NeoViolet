package media

import (
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRemoteHTTPClientLimitsConnectionSetupWithoutBodyDeadline(t *testing.T) {
	client := newRemoteHTTPClient()
	if client.Timeout != 0 {
		t.Fatalf("Client.Timeout = %v, want no total request deadline", client.Timeout)
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("Transport type = %T, want *http.Transport", client.Transport)
	}
	if got, want := transport.ResponseHeaderTimeout, 30*time.Second; got != want {
		t.Errorf("ResponseHeaderTimeout = %v, want %v", got, want)
	}
	if transport.TLSHandshakeTimeout <= 0 {
		t.Error("TLSHandshakeTimeout must be bounded")
	}
}

func TestRemoteConnectionTimesOutWhenBodyStops(t *testing.T) {
	conn, peer := net.Pipe()
	defer func() { _ = conn.Close() }()
	defer func() { _ = peer.Close() }()
	reader := &remoteConn{Conn: conn, idle: 20 * time.Millisecond}
	_, err := reader.Read(make([]byte, 1))
	var timeout net.Error
	if !errors.As(err, &timeout) || !timeout.Timeout() {
		t.Fatalf("stalled read = %v, want timeout", err)
	}
}

func TestRemoteRedirectOmitsReferer(t *testing.T) {
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Referer() != "" {
			t.Error("remote audio redirect sent a Referer")
		}
		if r.URL.Query().Get("token") != "destination-value" {
			t.Error("redirect destination query was changed")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer destination.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL+"/track?token=destination-value", http.StatusFound)
	}))
	defer source.Close()
	client := newRemoteHTTPClient()
	defer client.CloseIdleConnections()
	resp, err := client.Get(source.URL + "/track?token=source-value")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("redirect status = %d, want %d", resp.StatusCode, http.StatusNoContent)
	}
}
func TestRemoteCacheSizeLimit(t *testing.T) {
	for _, size := range []int64{8, -1, 9} {
		for _, data := range []string{"12345678", "123456789"} {
			if size >= 0 && int64(len(data)) != size {
				continue
			}
			resp := &http.Response{Body: io.NopCloser(bytes.NewBufferString(data)), ContentLength: size}
			cache, err := downloadAudio(resp, 8)
			if len(data) > 8 {
				if err == nil {
					_ = cache.Close()
					t.Fatalf("accepted oversized response with length %d", size)
				}
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(cache.file)
			_ = cache.Close()
			if err != nil || string(got) != data {
				t.Fatalf("cache at limit = %q, %v", got, err)
			}
		}
	}
}
