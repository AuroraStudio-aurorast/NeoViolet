package upnp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

const descriptionXML = `<root><device><deviceType>urn:schemas-upnp-org:device:MediaRenderer:1</deviceType><friendlyName>Living &amp; Dining</friendlyName>
<serviceList>
<service><serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType><controlURL>/av</controlURL></service>
<service><serviceType>urn:schemas-upnp-org:service:ConnectionManager:1</serviceType><controlURL>/cm</controlURL></service>
<service><serviceType>urn:schemas-upnp-org:service:RenderingControl:1</serviceType><controlURL>volume</controlURL></service>
</serviceList></device></root>`

func TestDiscovery(t *testing.T) {
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/desc.xml" {
			t.Error(r.Method, r.URL.Path)
		}
		_, _ = io.WriteString(w, descriptionXML)
	}))
	defer httpServer.Close()
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()
	packet := func(uri string) []byte {
		return []byte("HTTP/1.1 200 OK\r\nST: " + rendererType + "1\r\nLOCATION: " + uri + "\r\n\r\n")
	}
	if location(packet(httpServer.URL), netip.MustParseAddr("192.168.1.10")) != "" {
		t.Fatal("accepted a different host")
	}
	done := make(chan error, 1)
	go func() {
		var buf [2048]byte
		n, peer, err := server.ReadFromUDP(buf[:])
		if err != nil || !strings.Contains(string(buf[:n]), "ST: "+rendererType+"1") {
			done <- errors.New("missing search target")
			return
		}
		for range 2 {
			_, err = server.WriteToUDP(packet(httpServer.URL+"/desc.xml"), peer)
		}
		done <- err
	}()
	devices, err := discover(t.Context(), server.LocalAddr().(*net.UDPAddr).AddrPort(), 300*time.Millisecond)
	if err != nil || len(devices) != 1 || devices[0].Name != "Living & Dining" || devices[0].Location != httpServer.URL+"/desc.xml" {
		t.Fatal(devices, err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = discover(ctx, server.LocalAddr().(*net.UDPAddr).AddrPort(), time.Second); err == nil {
		t.Fatal("ignored cancellation")
	}
}

func TestDescriptionIsolation(t *testing.T) {
	for _, raw := range []string{"http://example.org/test", "https://192.168.1.2", "http://192.168.1.1:0/", "http://user:pass@127.0.0.1/", "http://0.0.0.0/", "http://169.254.169.254/", "http://8.8.8.8/"} {
		if _, err := describe(t.Context(), raw); err == nil || strings.Contains(err.Error(), "pass") {
			t.Fatal(raw, err)
		}
	}
	var contacted bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/unrelated", http.StatusFound)
		case "/huge":
			_, _ = io.WriteString(w, strings.Repeat("X", maxXML+1))
		case "/foreign":
			_, _ = io.WriteString(w, strings.Replace(descriptionXML, "/av", "http://192.168.1.2/control", 1))
		case "/unrelated":
			contacted = true
		default:
			fmt.Fprint(w, "<root/>")
		}
	}))
	defer s.Close()
	for _, path := range []string{"/redirect", "/huge", "/foreign", "/wrong"} {
		if _, err := describe(t.Context(), s.URL+path); err == nil {
			t.Fatal(path)
		}
	}
	if contacted {
		t.Fatal("redirect followed")
	}
}

func TestSOAP(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			_, _ = io.WriteString(w, descriptionXML)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		switch r.Header.Get("SOAPAction") {
		case `"urn:schemas-upnp-org:service:ConnectionManager:1#GetProtocolInfo"`:
			if strings.Contains(string(body), "InstanceID") || r.URL.Path != "/cm" {
				t.Error("bad ConnectionManager request")
			}
			_, _ = io.WriteString(w, `<Envelope><Body><GetProtocolInfoResponse><Sink>http-get:*:audio/mpeg:*</Sink></GetProtocolInfoResponse></Body></Envelope>`)
		case `"urn:schemas-upnp-org:service:AVTransport:1#SetAVTransportURI"`:
			if !strings.Contains(string(body), "<InstanceID>0</InstanceID><CurrentURI>a&amp;b</CurrentURI>") {
				t.Error("missing escape or wrong instance")
			}
			w.WriteHeader(500)
			_, _ = io.WriteString(w, `<Envelope><Body><Fault><detail><UPnPError><errorCode>714</errorCode></UPnPError></detail></Fault></Body></Envelope>`)
		default:
			t.Errorf("unexpected action %q", r.Header.Get("SOAPAction"))
		}
	}))
	defer s.Close()
	device, err := describe(t.Context(), s.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer device.client.CloseIdleConnections()
	reply, err := device.call(t.Context(), device.connection, "GetProtocolInfo")
	if err != nil || reply["Sink"] != "http-get:*:audio/mpeg:*" {
		t.Fatal(reply, err)
	}
	if _, err = device.call(t.Context(), device.transport, "SetAVTransportURI", "CurrentURI", "a&b", "CurrentURIMetaData", ""); err == nil || !strings.Contains(err.Error(), "714") {
		t.Fatal(err)
	}
}
