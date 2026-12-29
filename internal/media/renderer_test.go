package media

import (
	"net/http"
	"net/netip"
	"testing"
)

func TestRendererPeerRestriction(t *testing.T) {
	local := netip.MustParseAddr("127.0.0.1")
	for _, tc := range []struct {
		peer   string
		status int
	}{{"127.0.0.1", 200}, {"127.0.0.2", 404}, {"0.0.0.0", 0}, {"192.168.0.2", 0}, {"8.8.8.8", 0}} {
		input, err := Buffer("stdin", []byte("track"))
		if err != nil {
			t.Fatal(err)
		}
		stream, err := ServeRenderer(t.Context(), input, ".flac", "audio/flac", local, netip.MustParseAddr(tc.peer))
		if tc.status == 0 {
			if err == nil || input.data != nil {
				t.Fatalf("unsafe binding %s", tc.peer)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, stream.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if err = stream.Close(); err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != tc.status || tc.status == 200 && resp.Header.Get("Content-Type") != "audio/flac" {
			t.Fatal(tc.peer, resp.StatusCode)
		}
	}
}
