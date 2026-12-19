package audio

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
)

func TestRemoteSourceRecognizesHTTPSSchemesCaseInsensitively(t *testing.T) {
	for _, value := range []string{
		"http://audio.example.test/track.mp3",
		"https://audio.example.test/track.mp3",
		"HTTP://audio.example.test/track.mp3",
		"HtTpS://audio.example.test/track.mp3",
	} {
		if !audiourl.IsHTTP(value) {
			t.Errorf("audiourl.IsHTTP(%q) = false, want true", value)
		}
	}
	for _, value := range []string{"/music/track.mp3", "ftp://audio.example.test/track.mp3"} {
		if audiourl.IsHTTP(value) {
			t.Errorf("audiourl.IsHTTP(%q) = true, want false", value)
		}
	}
}

func TestPlayerPathRedactsRemoteCredentialsQueryAndFragment(t *testing.T) {
	p := NewPlayer()
	p.source.Name = "https://user:password@audio.example.test/music/track.mp3?token=signed-value#chapter"
	if got, want := p.Path(), "https://audio.example.test/music/track.mp3"; got != want {
		t.Fatalf("Path() = %q, want redacted URL %q", got, want)
	}
}

func TestPlayerPathPreservesLocalFilePaths(t *testing.T) {
	p := NewPlayer()
	p.source.Name = "/music/track.mp3"
	if got, want := p.Path(), p.source.Name; got != want {
		t.Fatalf("Path() = %q, want %q", got, want)
	}
}

func TestRemoteRequestErrorRedactsSecrets(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		_ = conn.Close()
	}))
	defer server.Close()
	player := NewPlayer()
	err := player.Open(server.URL + "/audio.mp3?token=private-secret")
	if err == nil {
		t.Fatal("expected failed request")
	}
	if strings.Contains(err.Error(), "private-secret") {
		t.Fatalf("request error exposed signed URL: %v", err)
	}
}

func TestRemotePlayerCloseCancelsStalledOpen(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		close(started)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	defer close(release)
	player := NewPlayer()
	opened := make(chan error, 1)
	go func() { opened <- player.Open(server.URL + "/audio.mp3") }()
	<-started
	closed := make(chan error, 1)
	go func() { closed <- player.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close remained blocked on Open")
	}
	select {
	case err := <-opened:
		if err == nil {
			t.Fatal("cancelled Open succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("Open did not stop after Close")
	}
}

func TestRemoteRedirectErrorRedactsNestedURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "/bad%zz.mp3?token=redirect-secret")
		w.WriteHeader(http.StatusFound)
	}))
	defer server.Close()
	player := NewPlayer()
	err := player.Open(server.URL + "/audio.mp3?token=original-secret")
	if err == nil {
		t.Fatal("malformed redirect was accepted")
	}
	for _, secret := range []string{"redirect-secret", "original-secret"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("request error exposes %q: %v", secret, err)
		}
	}
}

func TestMalformedRemoteSourceRedactsCredentials(t *testing.T) {
	const source = "HTTPS://audio.example.test/bad%zz.mp3?token=private-value"
	if strings.Contains(audiourl.Redact(source), "private-value") {
		t.Fatal("malformed remote source leaked its query")
	}
	if err := NewPlayer().Open(source); err == nil || strings.Contains(err.Error(), "private-value") {
		t.Fatal("opening a malformed source must fail without echoing its query")
	}
}
