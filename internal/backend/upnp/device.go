// Package upnp sends individual tracks to a user-selected LAN MediaRenderer.
package upnp

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
)

const (
	rendererType = "urn:schemas-upnp-org:device:MediaRenderer:"
	serviceType  = "urn:schemas-upnp-org:service:"
	maxXML       = 512 << 10
)

// Device is an explicit selection, never an instruction to start playback.
type Device struct{ Name, Location string }

type service struct {
	Type string `xml:"serviceType"`
	URL  string `xml:"controlURL"`
}

type description struct {
	Type     string        `xml:"deviceType"`
	Name     string        `xml:"friendlyName"`
	Services []service     `xml:"serviceList>service"`
	Devices  []description `xml:"deviceList>device"`
}

type renderer struct {
	Device
	client                        *http.Client
	local, peer                   netip.Addr
	transport, volume, connection service
}

func versioned(value, prefix string) bool {
	v, ok := strings.CutPrefix(value, prefix)
	n, err := strconv.ParseUint(v, 10, 16)
	return ok && err == nil && n > 0
}

func (d *description) find() *description {
	if versioned(d.Type, rendererType) {
		return d
	}
	for i := range d.Devices {
		if child := d.Devices[i].find(); child != nil {
			return child
		}
	}
	return nil
}

func resolve(base *url.URL, ref string) (*url.URL, error) {
	relative, err := url.Parse(strings.TrimSpace(ref))
	if err != nil {
		return nil, errors.New("invalid UPnP service URL")
	}
	u, err := config.RendererURL(base.ResolveReference(relative).String())
	if err != nil || u.Hostname() != base.Hostname() {
		return nil, errors.New("UPnP service points outside the selected device")
	}
	return u, nil
}

// No proxy or redirects. Pin every control endpoint to the description IP.
func describe(ctx context.Context, location string) (*renderer, error) {
	u, err := config.RendererURL(location)
	if err != nil {
		return nil, err
	}
	r := &renderer{Device: Device{Location: location}, peer: netip.MustParseAddr(u.Hostname()), client: &http.Client{
		Transport:     &http.Transport{DisableCompression: true, MaxResponseHeaderBytes: 64 << 10, IdleConnTimeout: 15 * time.Second},
		Timeout:       3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	ok := false
	defer func() {
		if !ok {
			r.client.CloseIdleConnections()
		}
	}()
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		if local, ok := info.Conn.LocalAddr().(*net.TCPAddr); ok {
			r.local = local.AddrPort().Addr().Unmap()
		}
	}}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodGet, location, nil)
	if err != nil {
		return nil, err
	}
	data, err := r.request(req)
	if err != nil {
		return nil, err
	}
	var root struct {
		Base   string      `xml:"URLBase"`
		Device description `xml:"device"`
	}
	if err = xml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("UPnP description: %w", err)
	}
	d := root.Device.find()
	if d == nil {
		return nil, errors.New("device is not a UPnP MediaRenderer")
	}
	r.Name = strings.TrimSpace(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) {
			return -1
		}
		return c
	}, d.Name))
	if r.Name == "" {
		r.Name = u.Hostname()
	}
	if root.Base != "" {
		u, err = resolve(u, root.Base)
		if err != nil {
			return nil, err
		}
	}
	for _, s := range d.Services {
		var dest *service
		switch {
		case versioned(s.Type, serviceType+"AVTransport:"):
			dest = &r.transport
		case versioned(s.Type, serviceType+"RenderingControl:"):
			dest = &r.volume
		case versioned(s.Type, serviceType+"ConnectionManager:"):
			dest = &r.connection
		default:
			continue
		}
		if s.URL == "" {
			continue
		}
		endpoint, err := resolve(u, s.URL)
		if err != nil {
			return nil, err
		}
		s.URL = endpoint.String()
		*dest = s
	}
	if r.transport.URL == "" || !r.local.Is4() {
		return nil, errors.New("UPnP renderer lacks a usable AVTransport endpoint")
	}
	ok = true
	return r, nil
}

func (r *renderer) request(req *http.Request) ([]byte, error) {
	// #nosec G704 -- only validated device and same-IP control endpoints reach this client.
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusInternalServerError {
		return nil, fmt.Errorf("UPnP HTTP status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxXML+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxXML {
		return nil, errors.New("oversized UPnP response")
	}
	if resp.StatusCode != http.StatusOK {
		var fault struct {
			Code string `xml:"Body>Fault>detail>UPnPError>errorCode"`
		}
		if xml.Unmarshal(data, &fault) == nil {
			if code, err := strconv.Atoi(fault.Code); err == nil {
				return nil, fmt.Errorf("UPnP error %d", code)
			}
		}
		return nil, errors.New("UPnP service rejected the request")
	}
	return data, nil
}

type field struct {
	XMLName xml.Name
	Value   string `xml:",chardata"`
}

func (r *renderer) call(ctx context.Context, s service, action string, args ...string) (map[string]string, error) {
	if s.URL == "" {
		return nil, fmt.Errorf("UPnP %s unavailable", action)
	}
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body>`)
	fmt.Fprintf(&b, `<u:%s xmlns:u="%s">`, action, s.Type)
	if s != r.connection {
		b.WriteString("<InstanceID>0</InstanceID>")
	}
	if len(args)%2 != 0 {
		return nil, errors.New("unpaired SOAP argument")
	}
	for i := 0; i+1 < len(args); i += 2 {
		fmt.Fprintf(&b, "<%s>", args[i])
		if err := xml.EscapeText(&b, []byte(args[i+1])); err != nil {
			return nil, err
		}
		fmt.Fprintf(&b, "</%s>", args[i])
	}
	fmt.Fprintf(&b, "</u:%s></s:Body></s:Envelope>", action)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL, &b)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", `"`+s.Type+"#"+action+`"`)
	data, err := r.request(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	var envelope struct {
		Body struct {
			Response struct {
				XMLName xml.Name
				Fields  []field `xml:",any"`
			} `xml:",any"`
		} `xml:"Body"`
	}
	if err = xml.Unmarshal(data, &envelope); err != nil {
		return nil, fmt.Errorf("UPnP %s: %w", action, err)
	}
	response := envelope.Body.Response
	if response.XMLName.Local != action+"Response" {
		return nil, fmt.Errorf("unexpected UPnP %s response", action)
	}
	result := make(map[string]string, len(response.Fields))
	for _, f := range response.Fields {
		result[f.XMLName.Local] = strings.TrimSpace(f.Value)
	}
	return result, nil
}
