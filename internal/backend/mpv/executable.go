package mpv

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Only an empty selection permits PATH lookup. A broken explicit path must
// not redirect playback to another executable with the same name.
func executable(path string) (string, error) {
	if path == "" {
		found, err := exec.LookPath(executableName)
		if err != nil {
			return "", fmt.Errorf("mpv not found on PATH; set mpv_path or --mpv-path")
		}
		path = found
	}
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\x00\r\n") {
		return "", fmt.Errorf("choose an absolute path to the mpv executable")
	}
	if executableName == "mpv.exe" && !strings.EqualFold(filepath.Ext(path), ".exe") {
		return "", fmt.Errorf("choose the mpv .exe file")
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("mpv executable: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("choose the mpv executable file, not a directory or device")
	}
	// Check execute permission using the same OS rules as process launch.
	if _, err = exec.LookPath(path); err != nil {
		return "", fmt.Errorf("cannot execute mpv: %w", err)
	}
	return path, nil
}
