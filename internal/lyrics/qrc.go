package lyrics

import (
	"fmt"
	"io"
	"regexp"
)

var qrcWordRe = regexp.MustCompile(`([^(]+)\((\d+),(\d+)\)`)

func init() {
	RegisterParser(FormatDescriptor{Name: "qrc", DisplayName: "QQ Music Word-for-Word Lyrics", Source: Sidecar, Extensions: []string{".qrc"}, LyricParser: &qrcParser{}})
}

type qrcParser struct{}

func (p *qrcParser) Parse(r io.Reader, sourcePath string) (*Data, error) {
	data, err := readAllWithLimit(r)
	if err != nil {
		return nil, fmt.Errorf("read qrc: %w", err)
	}

	lyrics, err := parseWordTimedFile(data, "qrc", qrcGroups)
	if err != nil {
		return nil, err
	}
	lyrics.Path = sourcePath
	return lyrics, nil
}
