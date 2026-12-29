package catalog

import (
	"slices"
	"testing"
)

func TestDescriptors(t *testing.T) {
	ids := IDs()
	if len(ids) == 0 || ids[0] != Default {
		t.Fatal(ids)
	}
	seen := map[string]bool{}
	for _, id := range ids {
		d, ok := Lookup(id)
		if !ok || d.ID != id || seen[id] || id == "" || d.DisplayName == "" || d.Description == "" {
			t.Fatalf("invalid descriptor %+v", d)
		}
		seen[id] = true
		if d.LiveSwitch != slices.Contains(LiveIDs(), id) {
			t.Fatalf("live list disagrees for %s", id)
		}
		if d.Fallback != "" {
			target, ok := Lookup(d.Fallback)
			if !ok || !target.LiveSwitch || target.RemoteOutput || target.Fallback != "" || d.RemoteOutput {
				t.Fatalf("invalid fallback %s -> %s", id, d.Fallback)
			}
		}
	}
	ids[0] = "modified"
	if IDs()[0] != Default || Fallback(MPV) != Beep || Fallback(MPD) != "" || Fallback("unknown") != "" {
		t.Fatal("unsafe fallback or mutable IDs")
	}
}
