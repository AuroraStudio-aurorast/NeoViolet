package cmd

import (
	"bytes"
	"testing"

	"github.com/spf13/cobra"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/catalog"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/startup"
)

func TestRendererSelection(t *testing.T) {
	const location = "http://192.168.1.6:8080/device.xml"
	cmd := &cobra.Command{}
	cmd.Flags().String("upnp-device", "", "")
	cmd.Flags().String("backend", "", "")
	if err := cmd.ParseFlags([]string{"--backend", "upnp", "--upnp-device", location}); err != nil {
		t.Fatal(err)
	}
	saved := config.DefaultConfig()
	effective := playbackTarget(cmd, saved)
	if saved.UPnPDevice != "" || saved.PlaybackBackend != "beep" || effective.UPnPDevice != location || effective.PlaybackBackend != "upnp" {
		t.Fatal("invalid session override")
	}
	if _, err := (startup.BackendOverride{}).StartupFactory("upnp", effective); err != nil {
		t.Fatal(err)
	}
	if _, err := (startup.BackendOverride{}).StartupFactory("upnp", saved); err == nil {
		t.Fatal("accepted empty renderer")
	}
	var out bytes.Buffer
	if err := writeRenderers(&out, []catalog.Device{{Name: "Speaker", Location: location}}); err != nil || out.String() != "Speaker\t"+location+"\n" {
		t.Fatal(out.String(), err)
	}
}
