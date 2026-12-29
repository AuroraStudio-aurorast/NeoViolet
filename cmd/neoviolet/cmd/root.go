package cmd

import (
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend/catalog"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/logger"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/lyrics/fetch"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/startup"
	neoviolet "github.com/AuroraStudio-aurorast/neoviolet/internal/ui"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/version"
)

// rootCmd is the root CLI command for NeoViolet.
var rootCmd = &cobra.Command{
	Use:   "neoviolet [flags] [filepath|URL|-]",
	Short: "NeoViolet - a terminal music player",
	Long: `NeoViolet - a terminal music player

Use "-" as the file path to read audio data from stdin, e.g.:
  cat song.mp3 | neoviolet -
  curl -sL https://example.com/song.flac | neoviolet -

Open a direct online audio URL with:
  neoviolet https://example.com/song.flac`,
	Args: cobra.MaximumNArgs(1),
	// SilenceErrors lets us control error output in Execute().
	SilenceErrors: true,
	// Version enables the --version flag.
	Version: version.Version,
	RunE:    runRoot,
}

var (
	flagMPVPath   string
	flagVolume    int  // --vol: initial volume percentage (0–100)
	flagSeek      int  // --seek: seek to position in seconds
	flagXDGConfig bool // --xdg-config: use XDG standard config path
)

func init() {
	rootCmd.CompletionOptions.DisableDefaultCmd = true
	rootCmd.SetVersionTemplate("NeoViolet version {{.Version}}\n")
	rootCmd.Flags().String("backend", "", "override saved playback backend for this session ("+strings.Join(catalog.IDs(), ", ")+")")
	rootCmd.Flags().StringVar(&flagMPVPath, "mpv-path", "", "absolute mpv executable path for this session (overrides NEOVIOLET_MPV and mpv_path)")
	rootCmd.Flags().Bool("upnp-discover", false, "list LAN MediaRenderer description URLs and exit")
	rootCmd.Flags().String("upnp-device", "", "UPnP renderer description URL for this run")
	rootCmd.Flags().String("mpd-address", "", "dedicated MPD host:port or Unix socket (password via NEOVIOLET_MPD_PASSWORD)")
	rootCmd.Flags().String("mpd-partition", "", "existing MPD partition with an empty queue")
	rootCmd.Flags().String("mpd-music-dir", "", "absolute local path corresponding to the MPD music directory")
	rootCmd.Flags().IntVar(&flagVolume, "vol", 0, "initial volume (0-100, 0=default)")
	rootCmd.Flags().IntVar(&flagSeek, "seek", 0, "seek to position in seconds at start")
	rootCmd.Flags().BoolVar(&flagXDGConfig, "xdg-config", false, "store config at XDG standard path (~/.config/neoviolet/config.json)")
}

func playbackTarget(cmd *cobra.Command, target config.Config) config.Config {
	for key, dest := range map[string]*string{
		"backend": &target.PlaybackBackend, "upnp-device": &target.UPnPDevice,
		"mpd-address": &target.MPD.Address, "mpd-partition": &target.MPD.Partition, "mpd-music-dir": &target.MPD.MusicDir,
	} {
		if flag := cmd.Flags().Lookup(key); flag != nil && flag.Changed {
			*dest = flag.Value.String()
		}
	}
	return target
}

func mpvOverride(explicit bool, path string) string {
	if explicit {
		return path
	}
	return os.Getenv("NEOVIOLET_MPV")
}

func runRoot(cmd *cobra.Command, args []string) error {
	if list, _ := cmd.Flags().GetBool("upnp-discover"); list {
		return discoverRenderers(cmd)
	}
	if err := logger.Init(); err != nil {
		return err
	}
	defer func() { _ = logger.Close() }()

	// Apply --xdg-config before any config access
	config.SetXDGConfig(flagXDGConfig)

	var filePath string
	if len(args) > 0 {
		filePath = args[0]
	}

	var seekDuration time.Duration
	if flagSeek > 0 {
		seekDuration = time.Duration(flagSeek) * time.Second
	}

	// Read preferences before deciding whether macOS needs its AppKit context.
	needsWizard := !config.Exists()
	defaults := config.DefaultConfig()
	cfg := &defaults
	if !needsWizard {
		var err error
		cfg, err = config.Load()
		if err != nil {
			logger.Warn("Failed to load config", "err", err)
		}
	}
	// Resolve after loading config so --backend mpv honors a saved executable.
	override := startup.BackendOverride{MPVPath: mpvOverride(cmd.Flags().Changed("mpv-path"), flagMPVPath)}
	target := playbackTarget(cmd, *cfg)
	name := target.PlaybackBackend
	if cmd.Flags().Changed("backend") || catalog.StartupOnly(name) {
		factory, err := override.StartupFactory(name, target)
		if err != nil {
			cmd.PrintErrln(err)
			return err
		}
		override.Name, override.Factory = name, factory
	}
	// Keep the startup decision fixed when settings are saved during playback.
	mediaCtlEnabled := cfg.MediaCtl.Enabled

	// When enabled, the wizard and player must share one NSApplication context.
	// Running the wizard before MacOSRun can interfere with AppKit's event loop.
	return runWithOSMedia(mediaCtlEnabled, func() error {
		// Sweep expired online-lyrics cache files at startup (best effort).
		go func() {
			if dir, err := config.CacheDir(); err == nil {
				if n, err := fetch.CleanupExpired(dir); err == nil && n > 0 {
					logger.Info("lyrics cache cleanup", "removed", n)
				}
			}
		}()

		model := startup.New(filePath, cfg, needsWizard, seekDuration, flagVolume, override)
		if mediaCtlEnabled {
			model.EnableMedia()
		}
		defer model.Close()
		p := tea.NewProgram(model)

		// Binary stdin and the line-oriented path listener must not share a pipe.
		if filePath != "-" {
			go neoviolet.StdinListener(p)
		}

		_, err := p.Run()
		if err != nil {
			logger.Error("Program error", "err", err)
			return err
		}
		if player := model.Player(); player != nil {
			if player.ExitCode == 0 {
				// Normal quit: persist runtime volume to config
				player.Config.DefaultVolume = player.Audio.Volume
				if saveErr := player.Config.Save(); saveErr != nil {
					logger.Warn("Failed to save config on quit", "err", saveErr)
				}
			} else {
				logger.Info("Program exited with code", "code", player.ExitCode)
				os.Exit(player.ExitCode)
			}
		}
		logger.Info("Program exited")
		return nil
	})
}
