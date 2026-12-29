package config

import (
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// RendererURL accepts literal LAN addresses. Keep discovery, description and
// control requests independent of proxies, credentials and DNS changes.
func RendererURL(raw string) (*url.URL, error) {
	invalid := errors.New("choose a UPnP device description URL with a private IPv4 address (see --upnp-discover)")
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Fragment != "" || strings.HasSuffix(u.Host, ":") || strings.ContainsFunc(raw, unicode.IsControl) {
		return nil, invalid
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || !ip.Is4() || (!ip.IsPrivate() && !ip.IsLoopback()) {
		return nil, invalid
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return nil, invalid
		}
	}
	return u, nil
}
