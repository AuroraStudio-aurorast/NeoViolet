package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics/fetch"
)

func TestLocalSelection(t *testing.T) {
	base := filepath.Join(t.TempDir(), "test")
	for ext, body := range map[string]string{".lrc": "[00:01.00]local", ".srt": "1\n00:00:01,000 --> 00:00:03,000\nsubtitle\n\n", ".ttml": "<invalid>"} {
		if err := os.WriteFile(base+ext, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		mode            Mode
		preferred, want string
	}{
		{Automatic, "srt", "srt"}, {Automatic, "ttml", "lrc"}, {LocalOnly, "ttml", ""}, {OnlineOnly, "lrc", ""}, {Refresh, "lrc", ""}, {LocalOnly, "srt", "srt"},
	} {
		r := Request{Path: base + ".mp3", Mode: tc.mode, Preferred: tc.preferred, Priority: []string{"online", "lrc", "srt"}}
		d, err := r.Local(context.Background())
		if err != nil || (d == nil) != (tc.want == "") || d != nil && (d.Origin.Source != lyrics.Sidecar || d.Origin.Format != tc.want) {
			t.Fatalf("%+v: %+v %v", tc, d, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (Request{Path: base + ".mp3"}).Local(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func testResolver(provider Provider) (Resolver, Request) {
	return Resolver{Provider: provider, Options: fetch.Opts{Cache: fetch.NewCache(), RateLimit: fetch.NewRateLimit(), BaseURL: "https://example.test"}}, Request{Priority: []string{"online"}, OnlineEnabled: true, Track: fetch.TrackMeta{Title: "Title", Artist: "Artist"}}
}

func TestSessionReplayAndSupersession(t *testing.T) {
	counter := 0
	s, r := testResolver(func(context.Context, fetch.TrackMeta, fetch.Opts) (*lyrics.Data, error) {
		counter++
		return &lyrics.Data{Offset: counter}, nil
	})
	_, old, _ := s.Online(r)
	if _, again, _ := s.Online(r); again != nil {
		t.Fatal("duplicate pending work")
	}
	r.Generation++
	_, newer, _ := s.Online(r)
	ctx := context.Background()
	mounted, err := newer(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = old(ctx)
	if err := s.Options.RateLimit.SetRateLimited(s.Options.BaseURL, time.Minute); err != nil {
		t.Fatal(err)
	}
	got, cmd, err := s.Online(r)
	if err != nil || cmd != nil || got != mounted || counter != 2 {
		t.Fatalf("bad replay: %+v, %v, %d", got, err, counter)
	}
}

func TestPendingFailures(t *testing.T) {
	for _, failure := range []error{fetch.ErrNotFound, fetch.ErrNoMatch, fetch.ErrOffline, context.Canceled} {
		s, r := testResolver(func(context.Context, fetch.TrackMeta, fetch.Opts) (*lyrics.Data, error) { return nil, failure })
		_, cmd, _ := s.Online(r)
		if _, err := cmd(context.Background()); !errors.Is(err, failure) {
			t.Fatal(err)
		}
		state, _, ok := s.Options.Cache.Lookup(r.Signature())
		negative := errors.Is(failure, fetch.ErrNotFound) || errors.Is(failure, fetch.ErrNoMatch)
		if ok != negative || ok && state != fetch.CacheNotFound {
			t.Errorf("%v: %v %v", failure, state, ok)
		}
	}
}

func TestRefreshOnlyBypassesDisk(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	config.SetXDGConfig(true)
	t.Cleanup(func() { config.SetXDGConfig(false) })
	s, r := testResolver(func(context.Context, fetch.TrackMeta, fetch.Opts) (*lyrics.Data, error) {
		return nil, fetch.ErrNotFound
	})
	sig := r.Signature()
	if err := fetch.Save(fetch.CacheFile{Version: 1, Provider: s.Options.BaseURL, Sig: sig, State: "notfound", FetchedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []Mode{OnlineOnly, Refresh} {
		r.Mode = mode
		_, cmd, err := s.Online(r)
		if err != nil || cmd == nil {
			t.Fatal(err)
		}
		if _, ok := fetch.Load(sig, s.Options.BaseURL); !ok {
			t.Fatal("removed before execution")
		}
		_, _ = cmd(context.Background())
		if _, ok := fetch.Load(sig, s.Options.BaseURL); ok != (mode == OnlineOnly) {
			t.Fatalf("mode %d: disk hit=%v", mode, ok)
		}
	}
}
