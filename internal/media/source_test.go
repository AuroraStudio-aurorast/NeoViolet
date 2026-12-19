package media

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
	"time"
)

func TestReadInputLimitsAndCancellation(t *testing.T) {
	for _, tc := range []struct {
		value string
		ok    bool
	}{{"abcdefgh", true}, {"abcdefghi", false}} {
		got, err := readInput(t.Context(), io.NopCloser(strings.NewReader(tc.value)), 8)
		if (err == nil) != tc.ok || tc.ok && string(got) != tc.value {
			t.Fatalf("read %q = %q, %v", tc.value, got, err)
		}
	}
	reader, writer := io.Pipe()
	defer func() { _ = writer.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := readInput(ctx, reader, 8); result <- err }()
	if _, err := writer.Write([]byte("a")); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation left stdin reader blocked")
	}
}

func TestMaterializedBufferLifetime(t *testing.T) {
	data := bytes.Repeat([]byte("music"), 40000)
	input, err := Buffer("stdin", data)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = input.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := input.Materialize(ctx, ".mid"); !errors.Is(err, context.Canceled) || input.File() != nil {
		t.Fatalf("cancelled materialization: %v", err)
	}
	if err := input.Materialize(t.Context(), ".mid"); err != nil {
		t.Fatal(err)
	}
	path := input.File().Name()
	got, err := io.ReadAll(input.Reader())
	if err != nil || !bytes.Equal(got, data) || filepath.Ext(path) != ".mid" {
		t.Fatal("bad input", err)
	}
	for range 2 {
		if err := input.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary directory remains: %v", err)
	}
}

func TestDisplayFieldsDoNotRetainSignedURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != "secret" {
			t.Error("missing signature")
		}
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write([]byte("test"))
	}))
	defer server.Close()
	input, err := Open(t.Context(), server.URL+"/file.WAV?token=secret#fragment")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = input.Close() }()
	if input.Path != server.URL+"/file.WAV" || input.Title != strings.TrimPrefix(input.Path, "http://") || input.Extension != ".wav" || input.MIME != "audio/wav" {
		t.Fatal("incorrect display fields or format hints")
	}
}
