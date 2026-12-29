package upnp

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
)

// Discover performs a bounded, read-only SSDP search on the default IPv4
// multicast interface. It never selects or controls an answering device.
func Discover(ctx context.Context) ([]Device, error) {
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

func discover(ctx context.Context, target netip.AddrPort, window time.Duration) ([]Device, error) {
	var config net.ListenConfig
	conn, err := config.ListenPacket(ctx, "udp4", "0.0.0.0:0")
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
	locations := map[string]bool{}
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
		if target.Addr().IsMulticast() && peer.IsLoopback() {
			continue
		}
		if raw := location(packet[:n], peer); raw != "" {
			locations[raw] = true
		}
	}
	var wg sync.WaitGroup
	results := make(chan Device, len(locations))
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
	var devices []Device
	for d := range results {
		devices = append(devices, d)
	}
	slices.SortFunc(devices, func(a, b Device) int { return strings.Compare(a.Location, b.Location) })
	return devices, ctx.Err()
}
