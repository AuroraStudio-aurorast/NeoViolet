package cmd

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/catalog"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/upnp"
)

func discoverRenderers(cmd *cobra.Command) error {
	devices, err := upnp.Discover(cmd.Context())
	if err != nil {
		cmd.PrintErrln(err)
		return err
	}
	return writeRenderers(cmd.OutOrStdout(), devices)
}

func writeRenderers(out io.Writer, devices []catalog.Device) error {
	if len(devices) == 0 {
		_, err := fmt.Fprintln(out, "No UPnP renderers found. You can specify a device description URL with --upnp-device.")
		return err
	}
	for _, device := range devices {
		if _, err := fmt.Fprintf(out, "%s\t%s\n", device.Name, device.Location); err != nil {
			return err
		}
	}
	return nil
}
