package upnp

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/pcm"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

func TestDeliveryNegotiation(t *testing.T) {
	const path = "../../../testdata/test_mp3_with_metadata.mp3"
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ sink, mime string }{
		{"http-get:*:audio/mp3:*,http-get:*:audio/wav:*", "audio/mp3"},
		{"http-get:*:audio/x-wav:*", "audio/x-wav"},
		{"rtsp-rtp-udp:*:audio/mpeg:*", ""},
	} {
		t.Run(tc.sink, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					_, _ = io.WriteString(w, descriptionXML)
					return
				}
				_, _ = io.WriteString(w, "<Envelope><Body><GetProtocolInfoResponse><Sink>"+tc.sink+"</Sink></GetProtocolInfoResponse></Body></Envelope>")
			}))
			defer s.Close()
			device, err := describe(t.Context(), s.URL)
			if err != nil {
				t.Fatal(err)
			}
			defer device.client.CloseIdleConnections()
			tr, err := device.prepare(t.Context(), playback.Source{Path: "stdin", Data: data}, pcm.Options{})
			if tc.mime == "" {
				if err == nil {
					_ = tr.stream.Close()
					t.Fatal("unsupported format accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tr.stream.Close() }()
			if !strings.Contains(tr.didl, "http-get:*:"+tc.mime+":*") || !strings.Contains(tr.didl, "Test Song") || !strings.Contains(tr.didl, tr.stream.URL) {
				t.Fatal("wrong DIDL")
			}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, tr.stream.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Range", "bytes=0-11")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			body, err := io.ReadAll(resp.Body)
			if err != nil || len(body) != 12 || resp.StatusCode != 206 || resp.Header.Get("Content-Type") != tc.mime {
				t.Fatal(err, resp.StatusCode)
			}
			if tc.mime == "audio/mp3" && !bytes.Equal(body, data[:12]) || tc.mime == "audio/x-wav" && string(body[8:]) != "WAVE" {
				t.Fatalf("unexpected content %q", body)
			}
		})
	}
}

func TestRemoteInputRemainsPrivate(t *testing.T) {
	data, err := os.ReadFile("../../../testdata/test_wav_no_metadata.wav")
	if err != nil {
		t.Fatal(err)
	}
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != "secret" {
			t.Error("lost signed query")
		}
		_, _ = w.Write(data)
	}))
	defer remote.Close()
	d := &simulator{state: "NO_MEDIA_PRESENT", volume: "40"}
	device := httptest.NewServer(d)
	defer device.Close()
	p, err := Factory(device.URL).Prepare(t.Context(), playback.Source{Path: remote.URL + "/track.wav?token=secret"}, playback.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	remote.Close()
	if err = p.Play(); err != nil {
		t.Fatal(err)
	}
	tr := p.(*player).track
	if strings.Contains(tr.didl+tr.path+tr.stream.URL, "secret") || strings.Contains(tr.didl, remote.URL) {
		t.Fatal("source escaped media cache")
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, tr.stream.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	got, err := io.ReadAll(resp.Body)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("failed cached delivery", err)
	}
}
