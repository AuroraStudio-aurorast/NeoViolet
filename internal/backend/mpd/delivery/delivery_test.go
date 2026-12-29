package delivery

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

const local = "127.0.0.1:6600"
const remote = "192.0.2.1:6600"

func TestMapping(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a song.ape")
	if err := os.WriteFile(path, []byte("MAC "), 0600); err != nil {
		t.Fatal(err)
	}
	src := playback.Source{Path: path}
	tr, err := Prepare(t.Context(), src, playback.Options{}, remote, root)
	if err != nil {
		t.Fatal(err)
	}
	if tr.URI != "a song.ape" {
		t.Fatal(tr.URI)
	}
	socket := "/mpd.sock"
	tr, err = Prepare(t.Context(), src, playback.Options{}, socket, "")
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || tr.URI != canonical {
		t.Fatal(tr.URI, err)
	}
	library := t.TempDir()
	link := filepath.Join(library, "escape.ape")
	if err := os.Symlink(path, link); err != nil {
		t.Skip(err)
	}
	for _, src := range []playback.Source{src, {Path: link}, {Path: "https://example.invalid/music?secret"}, {Data: []byte("stdin")}} {
		if _, err := Prepare(t.Context(), src, playback.Options{}, remote, library); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal(err)
		}
	}
}

func fetch(t *testing.T, uri, requested string, status int) []byte {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, uri, nil)
	if err != nil {
		t.Fatal(err)
	}
	if requested != "" {
		req.Header.Set("Range", requested)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != status {
		t.Fatal(resp.StatusCode, err)
	}
	return body
}

func TestServe(t *testing.T) {
	const path = "../../../../testdata/test_mp3_with_metadata.mp3"
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, src := range []playback.Source{{Path: path}, {Path: "stdin", Data: data}} {
		ctx, cancel := context.WithCancel(t.Context())
		tr, err := Prepare(ctx, src, playback.Options{}, "[::1]:6600", "")
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tr.Close() })
		if !strings.HasPrefix(tr.URI, "http://127.0.0.1:") || tr.Title == "" || tr.Artist == "" {
			t.Fatalf("wrong track %+v", tr)
		}
		fetch(t, tr.URI+"x", "", 404)
		if got := fetch(t, tr.URI, "bytes=5-16", 206); !bytes.Equal(got, data[5:17]) {
			t.Fatalf("bad range %q", got)
		}
		if err := errors.Join(tr.Close(), tr.Close()); err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, tr.URI, nil)
		if err != nil {
			t.Fatal(err)
		}
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
			t.Fatal("listener survived close")
		}
	}
}

func TestSignedURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != "secret" {
			t.Error("missing query")
		}
		_, _ = io.WriteString(w, "fLaC-stream")
	}))
	defer server.Close()
	tr, err := Prepare(t.Context(), playback.Source{Path: server.URL + "/track.flac?key=secret"}, playback.Options{}, local, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tr.Close() }()
	server.Close()
	if strings.Contains(tr.URI+tr.Title, "secret") || strings.Contains(tr.URI, "track") || string(fetch(t, tr.URI, "", 200)) != "fLaC-stream" {
		t.Fatal("failed to isolate signed URL")
	}
}

func TestSynthesis(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	path := filepath.Join("..", "..", "..", "audio", "synth", "testdata", "minimal.mod")
	src := playback.Source{Path: path}
	opts := playback.Options{TrackerBackend: "gotracker"}
	tr, err := Prepare(t.Context(), src, opts, local, "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tr.Close() }()
	if got := fetch(t, tr.URI, "bytes=0-11", 206); !strings.HasSuffix(tr.URI, ".wav") || len(got) != 12 || string(got[:4]) != "RIFF" || string(got[8:]) != "WAVE" {
		t.Fatalf("bad render %q", got)
	}
	if err := tr.Close(); err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(tmp); err != nil || len(files) != 0 {
		t.Fatalf("rendered files remain %v: %v", files, err)
	}
	if _, err := Prepare(t.Context(), playback.Source{Data: []byte("MThd")}, opts, local, ""); err == nil || !strings.Contains(err.Error(), "soundfont") {
		t.Fatal(err)
	}
}
