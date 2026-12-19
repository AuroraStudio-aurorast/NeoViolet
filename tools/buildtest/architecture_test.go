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
	cmd := exec.CommandContext(t.Context(), "go", "list", "-json=ImportPath,Deps",
		"./internal/playback/...", "./internal/lyrics/...", "./internal/ipc/...", "./internal/ui/...")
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
			ImportPath string
			Deps       []string
		}
		if err := decoder.Decode(&pkg); err != nil {
			t.Fatal(err)
		}
		name := strings.TrimPrefix(pkg.ImportPath, root)
		for _, dep := range pkg.Deps {
			if forbiddenDependency(name, strings.TrimPrefix(dep, root)) {
				t.Errorf("%s must not depend on %s", name, dep)
			}
		}
	}
}

func forbiddenDependency(pkg, dep string) bool {
	// The UI uses audio/format for probes and IPC reads a synth version.
	// Neither needs the player, the device driver or the speaker singleton.
	if dep == "audio" || under(dep, "github.com/gopxl/beep/v2/speaker") || under(dep, "github.com/ebitengine/oto") {
		return true
	}
	if under(pkg, "ui") {
		return false
	}
	if under(dep, "ui") || under(dep, "mediactl") || under(dep, "charm.land/bubbletea") || under(dep, "github.com/charmbracelet/bubbletea") {
		return true
	}
	if under(pkg, "ipc") {
		// Config shares the list of queue modes, but IPC must not drive playback.
		return dep == "playback" || under(dep, "lyrics")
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
