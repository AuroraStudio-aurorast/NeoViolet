package mpv

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExplicitExecutableOutsidePath(t *testing.T) {
	if !supported {
		t.Skip("unsupported platform")
	}
	t.Setenv("PATH", t.TempDir())
	dir := filepath.Join(t.TempDir(), "音乐 player")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "custom mpv.exe")
	if err := os.WriteFile(exe, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := executable(exe); err == nil && executableName != "mpv.exe" {
		t.Fatal("accepted non-executable")
	}
	// #nosec G302 -- private test fixture for executable resolution.
	if err := os.Chmod(exe, 0700); err != nil {
		t.Fatal(err)
	}
	if got, err := executable(exe); err != nil || got != exe {
		t.Fatalf("resolved %q: %v", got, err)
	}
	if _, err := executable(""); err == nil {
		t.Fatal("explicit path leaked into PATH lookup")
	}
	t.Setenv("PATH", dir)
	if err := os.Rename(exe, filepath.Join(dir, executableName)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{dir, exe, "mpv", "./mpv", exe + " --idle", exe + "\n"} {
		if _, err := executable(bad); err == nil {
			t.Fatalf("invalid explicit path %q silently selected a different program", bad)
		}
	}
	if got, err := executable(""); err != nil || got != filepath.Join(dir, executableName) {
		t.Fatalf("PATH resolution: %q, %v", got, err)
	}
}
