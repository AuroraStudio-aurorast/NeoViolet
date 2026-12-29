package upnp

import (
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

type simulator struct {
	sync.Mutex
	state, uri, elapsed, volume string
	failPlay                    bool
	stops                       int
}

func (d *simulator) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method == http.MethodGet {
		fmt.Fprint(w, descriptionXML)
		return
	}
	var message struct {
		Body struct {
			Action struct {
				XMLName xml.Name
				URI     string `xml:"CurrentURI"`
				Meta    string `xml:"CurrentURIMetaData"`
				Volume  string `xml:"DesiredVolume"`
				Target  string `xml:"Target"`
			} `xml:",any"`
		} `xml:"Body"`
	}
	if err := xml.NewDecoder(req.Body).Decode(&message); err != nil {
		http.Error(w, "XML", 400)
		return
	}
	d.Lock()
	defer d.Unlock()
	a := message.Body.Action
	name := a.XMLName.Local
	var reply string
	switch name {
	case "GetProtocolInfo":
		reply = "<Sink>http-get:*:audio/wav:*</Sink>"
	case "GetTransportInfo":
		reply = "<CurrentTransportState>" + d.state + "</CurrentTransportState><CurrentTransportStatus>OK</CurrentTransportStatus>"
	case "GetMediaInfo":
		reply = "<CurrentURI>" + d.uri + "</CurrentURI>"
	case "GetPositionInfo":
		uri := d.uri
		if d.state == "STOPPED" {
			uri = "previous-track"
		}
		reply = "<TrackURI>" + uri + "</TrackURI><TrackDuration>0:00:03</TrackDuration><RelTime>" + d.elapsed + "</RelTime>"
	case "SetAVTransportURI":
		if a.URI == "" || !strings.Contains(a.Meta, a.URI) {
			http.Error(w, "metadata", 400)
			return
		}
		d.uri, d.elapsed, d.state = a.URI, "0:00:00", "STOPPED"
	case "Play":
		if d.failPlay {
			d.failPlay = false
			http.Error(w, "fail", 500)
			return
		}
		d.state = "PLAYING"
	case "Pause":
		d.state = "PAUSED_PLAYBACK"
	case "Stop":
		d.state = "STOPPED"
		d.stops++
	case "Seek":
		d.elapsed = a.Target
	case "GetVolume":
		reply = "<CurrentVolume>" + d.volume + "</CurrentVolume>"
	case "SetVolume":
		d.volume = a.Volume
	default:
		http.Error(w, "unknown", 400)
		return
	}
	fmt.Fprintf(w, "<Envelope><Body><%sResponse>%s</%sResponse></Body></Envelope>", name, reply, name)
}

func simulated(t *testing.T) (*simulator, func() playback.Player) {
	t.Helper()
	d := &simulator{state: "NO_MEDIA_PRESENT", volume: "40"}
	server := httptest.NewServer(d)
	t.Cleanup(server.Close)
	factory := Factory(server.URL + "/desc.xml")
	return d, func() playback.Player {
		t.Helper()
		p, err := factory.Prepare(t.Context(), playback.Source{Path: "../../../testdata/test_wav_no_metadata.wav"}, playback.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = p.Close() })
		return p
	}
}

func TestSession(t *testing.T) {
	d, open := simulated(t)
	a := open()
	s := playback.Session{Volume: .5}
	defer s.Close()
	replace := func(p playback.Player) error { return s.Replace(p, playback.EffectsSettings{}) }
	if err := replace(a); err != nil {
		t.Fatal(err)
	}
	d.Lock()
	original, vol := d.uri, d.volume
	d.Unlock()
	if !a.IsPlaying() || a.Duration() != 3*time.Second || vol != "20" {
		t.Fatal(a.Duration(), vol)
	}
	a.Pause()
	if a.IsPlaying() {
		t.Fatal("pause failed")
	}
	if err := a.Seek(time.Second); err != nil || a.Position() != time.Second {
		t.Fatal(err, a.Position())
	}
	if err := a.Play(); err != nil {
		t.Fatal(err)
	}
	d.Lock()
	d.failPlay = true
	d.Unlock()
	if err := replace(open()); err == nil || s.Player != a || !a.IsPlaying() || a.Position() < time.Second {
		t.Fatal("failed to restore original", err, a.Position())
	}
	d.Lock()
	restored := d.uri
	d.Unlock()
	if restored != original {
		t.Fatal("restored wrong URI")
	}
	b := open()
	if err := replace(b); err != nil {
		t.Fatal(err)
	}
	d.Lock()
	uri, state, vol := d.uri, d.state, d.volume
	d.state, d.elapsed, d.uri = "STOPPED", "00:00:03", ""
	d.Unlock()
	if uri == original || state != "PLAYING" || vol != "20" {
		t.Fatal("stale close or repeated attenuation", state, vol)
	}
	waitEnded(t, b, false)
	if err := s.Rewind(); err != nil {
		t.Fatal(err)
	}
	if err := b.Play(); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	d.Lock()
	defer d.Unlock()
	if d.state != "STOPPED" || d.volume != "40" {
		t.Fatal("quit did not stop owned output")
	}
}

func waitEnded(t *testing.T, p playback.Player, wantError bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		ended, err := p.PlaybackEnd()
		if ended {
			if (err != nil) != wantError {
				t.Fatal("unexpected completion", err)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("missing player event")
}

func TestOtherController(t *testing.T) {
	d, open := simulated(t)
	p := open()
	d.Lock()
	d.state, d.uri = "PLAYING", "foreign"
	d.Unlock()
	if err := p.Play(); !errors.Is(err, errOwnership) {
		t.Fatal("busy renderer", err)
	}
	d.Lock()
	d.state = "STOPPED"
	d.Unlock()
	if err := p.Play(); err != nil {
		t.Fatal(err)
	}
	d.Lock()
	d.uri = "other"
	d.Unlock()
	waitEnded(t, p, true)
	if err := p.Seek(0); !errors.Is(err, errOwnership) {
		t.Fatal(err)
	}
	if err := p.Close(); !errors.Is(err, errOwnership) {
		t.Fatal(err)
	}
	d.Lock()
	defer d.Unlock()
	if d.uri != "other" || d.stops != 0 {
		t.Fatal("interrupted another controller")
	}
}

func TestPositionClock(t *testing.T) {
	for _, bad := range []string{"NOT_IMPLEMENTED", "", "1:60:01", "999999:01:02", "1:01:NaN", "0:00:60"} {
		if _, ok := parseTime(bad); ok {
			t.Fatal(bad)
		}
	}
	if d, ok := parseTime("1:02:03.75"); !ok || d != 3723750*time.Millisecond || timestamp(d) != "01:02:03" {
		t.Fatal(d)
	}
}

func TestLeaveExternalVolumeAlone(t *testing.T) {
	d, open := simulated(t)
	p := open()
	p.SetVolume(.5)
	if err := p.Play(); err != nil {
		t.Fatal(err)
	}
	d.Lock()
	d.volume = "16"
	d.Unlock()
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	d.Lock()
	defer d.Unlock()
	if d.volume != "16" {
		t.Fatal("external volume overwritten")
	}
}

func TestEarlyStopAndDisconnect(t *testing.T) {
	d := &simulator{state: "NO_MEDIA_PRESENT", volume: "40"}
	server := httptest.NewServer(d)
	defer server.Close()
	p, err := Factory(server.URL).Prepare(t.Context(), playback.Source{Path: "../../../testdata/test_wav_no_metadata.wav"}, playback.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	if err = p.Play(); err != nil {
		t.Fatal(err)
	}
	d.Lock()
	d.state = "STOPPED"
	d.Unlock()
	deadline := time.Now().Add(3 * time.Second)
	for p.IsPlaying() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if ended, err := p.PlaybackEnd(); ended || err != nil || p.IsPlaying() {
		t.Fatal("early stop treated as EOF", ended, err)
	}
	if err = p.Play(); err != nil {
		t.Fatal(err)
	}
	server.Close()
	waitEnded(t, p, true)
	if p.IsPlaying() {
		t.Fatal("lost device still playing")
	}
}
