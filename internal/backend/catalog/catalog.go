// Package catalog describes playback backends without linking their implementations.
// Configuration and presentation can inspect the same policy used by startup.
package catalog

// Stable identifiers are persisted in configuration and accepted by the CLI.
const (
	Beep    = "beep"
	MPV     = "mpv"
	MPD     = "mpd"
	UPnP    = "upnp"
	Default = Beep
)

// Descriptor describes a selectable backend, not the availability of a device
// or executable. The loaded player's interfaces determine actual capabilities.
type Descriptor struct {
	ID, DisplayName, Description                     string
	LiveSwitch, Effects, RemoteOutput, RequiresSetup bool
	Fallback                                         string // Empty forbids an automatic output change.
}

// Order is also the settings and completion order. All fields are values.
var entries = [...]Descriptor{
	{ID: Beep, DisplayName: "Beep", Description: "Built-in playback", LiveSwitch: true, Effects: true},
	{ID: MPV, DisplayName: "mpv", Description: "External mpv player", LiveSwitch: true, Effects: true, RequiresSetup: true, Fallback: Beep},
	{ID: MPD, DisplayName: "MPD", Description: "Dedicated Music Player Daemon", RemoteOutput: true, RequiresSetup: true},
	{ID: UPnP, DisplayName: "UPnP", Description: "LAN media renderer", RemoteOutput: true, RequiresSetup: true},
}

// Lookup returns a copy, so consumers cannot mutate the registry.
func Lookup(id string) (Descriptor, bool) {
	for _, d := range entries {
		if d.ID == id {
			return d, true
		}
	}
	return Descriptor{}, false
}

// IDs returns the available choices in presentation order.
func IDs() []string {
	ids := make([]string, 0, len(entries))
	for _, d := range entries {
		ids = append(ids, d.ID)
	}
	return ids
}

// LiveIDs omits backends that bind resources at startup.
func LiveIDs() []string {
	var ids []string
	for _, d := range entries {
		if d.LiveSwitch {
			ids = append(ids, d.ID)
		}
	}
	return ids
}

// Fallback never redirects unknown or remote outputs to local speakers.
func Fallback(id string) string {
	d, _ := Lookup(id)
	if d.RemoteOutput {
		return ""
	}
	return d.Fallback
}

// StartupOnly distinguishes a dedicated session from an unknown identifier.
func StartupOnly(id string) bool {
	d, ok := Lookup(id)
	return ok && !d.LiveSwitch
}

// Device is a discovered playback target. Discovery does not grant control.
type Device struct{ Name, Location string }
