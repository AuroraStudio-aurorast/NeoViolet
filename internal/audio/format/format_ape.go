package format

import (
	"fmt"
	"io"
	"os"

	"github.com/gopxl/beep/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/format/apestream"
)

func init() {
	// Register magic probe for bare APE files (starts with "MAC ").
	registerMagicProbe(func(buf []byte, n int) (string, bool) {
		if n >= 4 && string(buf[0:4]) == "MAC " {
			return ".ape", true
		}
		return "", false
	})

	registerFormat(formatHandler{
		extensions: []string{".ape"},
		mimeTypes:  []string{"audio/ape", "audio/x-ape"},
		probe:      probeMonkey,
		needsFile:  true,
		decodeSeeker: func(r io.ReadSeeker) (beep.StreamSeekCloser, beep.Format, error) {
			file, ok := r.(*os.File)
			if !ok {
				return nil, beep.Format{}, fmt.Errorf("ape: decode requires *os.File")
			}
			return apestream.Decode(file, file.Name())
		},
	})
}
