package mpv

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNativeBufferedInput(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "test_opus.opus"))
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Query().Get("token") != "secret" {
			t.Error("lost query")
		}
		_, _ = w.Write(data)
	}))
	defer server.Close()
	for _, kind := range []string{"remote", "stdin"} {
		t.Run(kind, func(t *testing.T) {
			p := realPlayer(t)
			want := "stdin"
			var err error
			if kind == "remote" {
				want = server.URL + "/track"
				err = p.OpenContext(t.Context(), want+"?token=secret")
			} else {
				err = p.OpenReaderContext(t.Context(), want, data)
			}
			if err != nil {
				t.Fatal(err)
			}
			if p.input != nil && p.input.Extension == ".wav" || p.Path() != want {
				t.Fatalf("expected native playback of %q, got %q with WAV=%t", want, p.Path(), p.input != nil && p.input.Extension == ".wav")
			}
			raw, err := p.session.command(t.Context(), "get_property", "path")
			if err != nil {
				t.Fatal(err)
			}
			var path string
			if err := json.Unmarshal(raw, &path); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil || info.Size() != int64(len(data)) || strings.Contains(path, "secret") {
				t.Fatalf("not the original cached file: %s, %v", raw, err)
			}
			if err := p.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("media cache leaked")
			}
		})
	}
	if os.Getenv("TEST_MPV") != "" && requests.Load() != 1 {
		t.Fatalf("downloads=%d", requests.Load())
	}
}

func TestRemoteSynthesisStillBlocked(t *testing.T) {
	data, err := os.ReadFile("../../audio/synth/testdata/minimal.mod")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) }))
	defer server.Close()
	p := &player{}
	err = p.OpenContext(t.Context(), server.URL+"/track.mp3?token=secret")
	if err == nil || !strings.Contains(err.Error(), "remote playback") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unexpected result: %v", err)
	}
}

func TestRemoteFormatFallbackUsesOneDownload(t *testing.T) {
	p := realPlayer(t)
	// Make this mpv process accept WAV only. The native Opus attempt must
	// fail, then the same download must supply NeoViolet's decoder.
	p.args = append(p.args, "--demuxer=lavf", "--demuxer-lavf-format=wav")
	data, err := os.ReadFile("../../../testdata/test_opus.opus")
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) > 1 {
			http.Error(w, "expired", http.StatusGone)
			return
		}
		_, _ = w.Write(data)
	}))
	defer server.Close()
	if err := p.OpenContext(t.Context(), server.URL+"/audio?token=secret"); err != nil {
		t.Fatal(err)
	}
	if p.input == nil || p.input.Extension != ".wav" || p.Duration() != 5*time.Second || requests.Load() != 1 || strings.Contains(p.Path(), "secret") {
		t.Fatal("fallback lost the original download or identity")
	}
}

func TestRemotePlaylistDoesNotFetchReferences(t *testing.T) {
	p := realPlayer(t)
	var requests atomic.Int32
	nested := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.Error(w, "unexpected", http.StatusForbidden)
	}))
	defer nested.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "#EXTM3U\n"+nested.URL+"/nested.mp3\n")
	}))
	defer server.Close()
	if err := p.OpenContext(t.Context(), server.URL+"/music"); err == nil || requests.Load() != 0 {
		t.Fatal("expected rejection without a nested request")
	}
}

func TestBufferedFallbackPreservesMetadata(t *testing.T) {
	p := realPlayer(t)
	p.args = append(p.args, "--demuxer=lavf", "--demuxer-lavf-format=wav")
	data, err := os.ReadFile("../../../testdata/test_mp3_with_metadata.mp3")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := p.OpenReaderContext(ctx, "stdin", data); err != nil {
		t.Fatal(err)
	}
	cancel() // the load worker's context ends before the controller starts playback
	if p.input == nil || p.input.Extension != ".wav" || p.Path() != "stdin" || p.Title() != "Test Song" || p.Artist() != "Test Artist" || p.Album() != "Test Album" {
		t.Fatalf("fallback metadata: %q %q %q %q", p.Path(), p.Title(), p.Artist(), p.Album())
	}
	if err := p.Play(); err != nil {
		t.Fatal(err)
	}
	until(t, func() bool { return p.Position() > 0 })
}

func TestExplicitTrackerRenderer(t *testing.T) {
	p := realPlayer(t)
	p.options.TrackerBackend = "gotracker"
	path := filepath.Join("..", "..", "audio", "synth", "testdata", "minimal.mod")
	if err := p.OpenContext(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	if p.input == nil || p.input.Extension != ".wav" || p.Path() != path || p.Duration() <= 0 {
		t.Fatal("explicit tracker preference did not reach the PCM renderer")
	}
}

func TestNativeFirstUnlessSynthesisConfigured(t *testing.T) {
	p := &player{}
	p.options.TrackerBackend = "auto"
	if p.useLocalSynth(".mid") || p.useLocalSynth(".mod") {
		t.Fatal("default should let mpv try native playback")
	}
	p.options.SoundfontPath = "custom.sf2"
	p.options.TrackerBackend = "openmpt"
	if !p.useLocalSynth(".mid") || !p.useLocalSynth(".midi") || !p.useLocalSynth(".mod") || p.useLocalSynth(".wav") || p.useLocalSynth(".unknown") {
		t.Fatal("unexpected synthesis routing")
	}
}
