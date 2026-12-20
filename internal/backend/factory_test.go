package backend

import "testing"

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
