package upnp

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/catalog"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
)

// Discover performs a bounded, read-only SSDP search on private IPv4
// multicast interfaces. It never selects or controls an answering device.
func Discover(ctx context.Context) ([]catalog.Device, error) {
	return discover(ctx, netip.MustParseAddrPort("239.255.255.250:1900"), 2500*time.Millisecond)
}

func location(packet []byte, from netip.Addr) string {
	resp, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(packet)), nil)
	if err != nil {
		return ""
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK || !versioned(resp.Header.Get("ST"), rendererType) {
		return ""
	}
	raw := resp.Header.Get("Location")
	u, err := config.RendererURL(raw)
	if err != nil || u.Hostname() != from.String() || u.RawQuery != "" {
		return ""
	}
	return raw
}

func discover(ctx context.Context, target netip.AddrPort, window time.Duration) ([]catalog.Device, error) {
	links, err := interfaces(target.Addr())
	if err != nil {
		return nil, err
	}
	type result struct {
		locations []string
		err       error
	}
	found := make(chan result, len(links))
	for _, link := range links {
		go func() {
			locations, err := search(ctx, link, target, window)
			found <- result{locations, err}
		}()
	}
	locations := map[string]bool{}
	var failures []error
	for range links {
		r := <-found
		if r.err != nil {
			failures = append(failures, r.err)
		}
		for _, raw := range r.locations {
			if len(locations) < 16 {
				locations[raw] = true
			}
		}
	}
	if len(failures) == len(links) {
		return nil, errors.Join(failures...)
	}
	var wg sync.WaitGroup
	results := make(chan catalog.Device, len(locations))
	for raw := range locations {
		wg.Go(func() {
			r, err := describe(ctx, raw)
			if err == nil {
				r.client.CloseIdleConnections()
				results <- r.Device
			}
		})
	}
	wg.Wait()
	close(results)
	var devices []catalog.Device
	for d := range results {
		devices = append(devices, d)
	}
	slices.SortFunc(devices, func(a, b catalog.Device) int { return strings.Compare(a.Location, b.Location) })
	return devices, ctx.Err()
}

// Preserve the interface address (not the masked subnet) for the UDP bind.
// This also works on a LAN with no default gateway.
func interfaces(target netip.Addr) ([]netip.Prefix, error) {
	if !target.IsMulticast() {
		return []netip.Prefix{netip.PrefixFrom(target, 32)}, nil
	}
	list, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var links []netip.Prefix
	for _, iface := range list {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagMulticast == 0 || iface.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addresses {
			link, err := netip.ParsePrefix(a.String())
			if err == nil && link.Addr().Is4() && link.Addr().IsPrivate() {
				links = append(links, link)
			}
		}
	}
	if len(links) == 0 {
		return nil, errors.New("no private IPv4 multicast interface available")
	}
	return links, nil
}

func search(ctx context.Context, link netip.Prefix, target netip.AddrPort, window time.Duration) ([]string, error) {
	var listen net.ListenConfig
	conn, err := listen.ListenPacket(ctx, "udp4", netip.AddrPortFrom(link.Addr(), 0).String())
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err = conn.SetDeadline(time.Now().Add(window)); err != nil {
		return nil, err
	}
	request := fmt.Sprintf("M-SEARCH * HTTP/1.1\r\nHOST: %s\r\nMAN: \"ssdp:discover\"\r\nMX: 2\r\nST: %s1\r\n\r\n", target, rendererType)
	if _, err = conn.WriteTo([]byte(request), net.UDPAddrFromAddrPort(target)); err != nil {
		return nil, err
	}
	var locations []string
	var packet [8192]byte
	for len(locations) < 16 {
		n, addr, err := conn.ReadFrom(packet[:])
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if e, ok := err.(net.Error); ok && e.Timeout() {
				break
			}
			return nil, err
		}
		peer := addr.(*net.UDPAddr).AddrPort().Addr().Unmap()
		if !link.Contains(peer) {
			continue
		}
		if raw := location(packet[:n], peer); raw != "" && !slices.Contains(locations, raw) {
			locations = append(locations, raw)
		}
	}
	return locations, nil
}
