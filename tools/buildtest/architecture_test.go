package buildtest

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

// Check transitive production dependencies, so a new adapter cannot silently
// reintroduce the backend through another package. Tests may use real fixtures.
func TestArchitectureDependencies(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "go", "list", "-json=ImportPath,Imports,Deps",
		"./internal/backend/upnp/...", "./internal/backend/catalog", "./internal/backend/mpv/...", "./internal/backend/mpd/...", "./internal/app/...", "./internal/config/...", "./internal/library/...", "./internal/playlist/...",
		"./internal/media/...", "./internal/audio/pcm/...", "./internal/audio/render/...", "./internal/audio/internal/source/...", "./internal/playback/...", "./internal/lyrics/...", "./internal/ipc/...", "./internal/ui/...")
	cmd.Dir = "../.."
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.String())
	}
	const root = "github.com/AuroraStudio-aurorast/neoviolet/internal/"
	decoder := json.NewDecoder(bytes.NewReader(data))
	for decoder.More() {
		var pkg struct {
			ImportPath    string
			Imports, Deps []string
		}
		if err := decoder.Decode(&pkg); err != nil {
			t.Fatal(err)
		}
		name := strings.TrimPrefix(pkg.ImportPath, root)
		if name == "backend/catalog" {
			for _, path := range pkg.Imports {
				if strings.HasPrefix(path, root) {
					t.Errorf("backend catalog must be independent of %s", path)
				}
			}
		}
		// app adapts OS events. A transitive path via app is intentional,
		// but the terminal must never register a second OS listener.
		if under(name, "ui") {
			for _, path := range pkg.Imports {
				if under(strings.TrimPrefix(path, root), "mediactl") {
					t.Errorf("%s must receive OS commands through app", name)
				}
			}
		}
		for _, dep := range pkg.Deps {
			if forbiddenDependency(name, strings.TrimPrefix(dep, root)) {
				t.Errorf("%s must not depend on %s", name, dep)
			}
		}
	}
}

func forbiddenDependency(pkg, dep string) bool {
	// Discovery, decoding and presentation never require the local speaker.
	if dep == "audio" || under(dep, "github.com/gopxl/beep/v2/speaker") || under(dep, "github.com/ebitengine/oto") {
		return true
	}
	if under(dep, "backend") && dep != "backend/catalog" {
		return !under(pkg, "backend/mpd") || !under(dep, "backend/mpd")
	}
	if under(pkg, "ui") {
		return false
	}
	if under(dep, "ui") || under(dep, "charm.land/bubbletea") || under(dep, "github.com/charmbracelet/bubbletea") {
		return true
	}
	if under(pkg, "backend/mpd") || under(pkg, "backend/upnp") {
		return under(dep, "ipc") || under(dep, "mediactl") || under(dep, "app") || under(dep, "lyrics")
	}
	if pkg == "app" {
		return under(dep, "audio") || under(dep, "lyrics")
	}
	if under(dep, "mediactl") {
		return true
	}
	if pkg == "backend/mpv" {
		// Shared codecs and PCM rendering are allowed; the concrete Beep
		// player, speaker, application host and GUI protocol are not.
		return under(dep, "app") || under(dep, "ipc") || under(dep, "lyrics") || under(dep, "config")
	}
	if pkg == "app/collection" {
		return dep == "playback" || under(dep, "ipc") || under(dep, "lyrics")
	}
	if under(pkg, "ipc") {
		// Config shares the list of queue modes, but IPC must not drive playback.
		return dep == "playback" || under(dep, "audio") || under(dep, "lyrics")
	}
	if under(pkg, "audio") {
		return under(dep, "ipc") || dep == "playback" || under(dep, "lyrics")
	}
	if under(dep, "ipc") || under(dep, "audio") || under(dep, "github.com/gopxl/beep") {
		return true
	}
	if under(pkg, "playback") {
		return under(dep, "lyrics") || under(dep, "config")
	}
	return dep == "playback" || (pkg == "lyrics" && under(dep, "config"))
}

func under(path, root string) bool {
	return path == root || strings.HasPrefix(path, root+"/")
}
