package config

import (
	"errors"
	"net"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

// Playback backend names and the default local daemon endpoint.
const (
	PlaybackBackendBeep = "beep"
	PlaybackBackendMPD  = "mpd"
	DefaultMPDAddress   = "127.0.0.1:6600"
)

// MPDConfig identifies the daemon and maps its music root to a local folder.
type MPDConfig struct {
	Address   string `json:"address"`
	Partition string `json:"partition"` // Empty selects the server's default partition.
	MusicDir  string `json:"music_dir"`
}

// Validate checks syntax without resolving names, connecting or accessing files.
func (m MPDConfig) Validate() error {
	if strings.ContainsFunc(m.Address, unicode.IsControl) || !strings.HasPrefix(m.Address, "/") && !validMPDTCPAddress(m.Address) {
		return errors.New("use an MPD host:port without credentials or an absolute socket path")
	}
	if strings.ContainsFunc(m.Partition, unicode.IsControl) || strings.TrimSpace(m.Partition) != m.Partition {
		return errors.New("MPD partition cannot contain control characters or surrounding whitespace")
	}
	if m.MusicDir != "" && (!filepath.IsAbs(m.MusicDir) || strings.ContainsFunc(m.MusicDir, unicode.IsControl)) {
		return errors.New("use an absolute MPD music directory or leave empty")
	}
	return nil
}

func validMPDTCPAddress(address string) bool {
	host, port, err := net.SplitHostPort(address)
	if err != nil || host == "" || strings.ContainsAny(host, "@/\\") || strings.ContainsFunc(host, unicode.IsSpace) {
		return false
	}
	if strings.HasPrefix(address, "[") {
		ip, err := netip.ParseAddr(host)
		if err != nil || !ip.Is6() {
			return false
		}
	}
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n > 0
}
