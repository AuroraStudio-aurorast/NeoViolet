package backend

import (
	"os"
	"testing"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/catalog"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

func TestPlaybackFactory(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := Factory("beep", ""); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mpv", "other"} {
		if _, err := Factory(name, ""); err == nil {
			t.Fatalf("unexpected backend %q", name)
		}
	}
}

func TestRegistryBindings(t *testing.T) {
	if len(providers) != len(catalog.IDs()) {
		t.Fatal("provider and catalog counts differ")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{MPVPath: exe, MPD: config.DefaultConfig().MPD, UPnPDevice: "http://192.168.1.2/device.xml"}
	for _, id := range catalog.IDs() {
		t.Run(id, func(t *testing.T) {
			d, _ := catalog.Lookup(id)
			factory, err := Startup(id, opts)
			if err != nil || factory == nil {
				t.Fatalf("unbound %q: %v", id, err)
			}
			p := factory(playback.Options{})
			if _, ok := p.(playback.EffectsController); ok != d.Effects {
				t.Errorf("effects mismatch for %s", id)
			}
			if err := p.Close(); err != nil {
				t.Fatal(err)
			}
			live, err := Factory(id, exe)
			if d.LiveSwitch != (err == nil && live != nil) {
				t.Fatalf("runtime policy for %s: %v", id, err)
			}
		})
	}
}
