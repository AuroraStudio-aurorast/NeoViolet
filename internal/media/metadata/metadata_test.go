package metadata

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestAPEv2ArtworkAndTitle(t *testing.T) {
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	var items []byte
	for _, item := range []struct{ key, value string }{{"Title", "Demo"}, {"Cover Art (Front)", "front.png\x00" + picture.String()}} {
		items = binary.LittleEndian.AppendUint32(items, uint32(len(item.value))) // #nosec G115 -- tiny test fixture.
		items = append(items, 0, 0, 0, 0)
		items = append(items, item.key+"\x00"+item.value...)
	}
	footer := make([]byte, 32)
	copy(footer, "APETAGEX")
	binary.LittleEndian.PutUint32(footer[8:], 2000)
	binary.LittleEndian.PutUint32(footer[12:], uint32(len(items)+32)) // #nosec G115 -- tiny fixture.
	binary.LittleEndian.PutUint32(footer[16:], 2)
	items = append(items, footer...)
	path := filepath.Join(t.TempDir(), "song.ape")
	if err := os.WriteFile(path, items, 0600); err != nil {
		t.Fatal(err)
	}
	for _, got := range []Info{ReadBytes(items), Read(path)} {
		if got.Title != "Demo" || got.Artwork == nil || got.Artwork.Bounds() != image.Rect(0, 0, 3, 2) {
			t.Fatalf("metadata = %+v", got)
		}
	}
}
