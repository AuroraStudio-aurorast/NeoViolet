package lyrics

import (
	"context"
	"os"
	"slices"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/logger"
)

// FormatDescriptor keeps parsing independent of the source lookup policy.
// Extensions are tried in order. Embedded lyrics use the audio file itself.
type FormatDescriptor struct {
	Name, DisplayName string
	Source            Source
	Extensions        []string
	LyricParser
}

// FindSidecar locates the input file for a local parser.
func (f FormatDescriptor) FindSidecar(audioPath string) string {
	if f.Source == Embedded {
		return audioPath
	}
	return findSidecarWithExt(audioPath, f.Extensions...)
}

var (
	parserNames []string
	parserMap   = map[string]FormatDescriptor{}
)

// RegisterParser runs during package initialization.
func RegisterParser(f FormatDescriptor) {
	if _, exists := parserMap[f.Name]; exists {
		logger.Warn("parser already registered", "name", f.Name)
		return
	}
	f.Extensions = slices.Clone(f.Extensions)
	parserMap[f.Name] = f
	parserNames = append(parserNames, f.Name)
}

// AvailableParsers returns the selectors in registration order.
func AvailableParsers() []string { return slices.Clone(parserNames) }

// Format returns a descriptor detached from the registry's extension slice.
func Format(name string) (FormatDescriptor, bool) {
	f, ok := parserMap[name]
	f.Extensions = slices.Clone(f.Extensions)
	return f, ok
}

// ParserDisplayName falls back to the selector for unknown formats.
func ParserDisplayName(name string) string {
	if f, ok := parserMap[name]; ok {
		return f.DisplayName
	}
	return name
}

// FindAndParse uses the configured local format priority.
func FindAndParse(audioPath string, priority []string) (*Data, error) {
	return FindAndParsePreferred(audioPath, priority, "")
}

// FindAndParsePreferred tries each enabled parser once, promoting preferred
// even if the previous track used a format outside the default list.
func FindAndParsePreferred(audioPath string, priority []string, preferred string) (*Data, error) {
	return ResolveLocal(context.Background(), audioPath, priority, preferred)
}

// Keep seeking available for embedded tags while interrupting further reads
// as soon as the track or requested format changes.
type lyricInput struct {
	*os.File
	ctx context.Context
}

func (in lyricInput) Read(p []byte) (int, error) {
	if err := in.ctx.Err(); err != nil {
		return 0, err
	}
	return in.File.Read(p)
}

// ResolveLocal checks cancellation during reads and between parser attempts.
func ResolveLocal(ctx context.Context, audioPath string, priority []string, preferred string) (*Data, error) {
	if len(priority) == 0 {
		priority = parserNames
	}
	seen := make(map[string]bool)
	for _, name := range append([]string{preferred}, priority...) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f, ok := parserMap[name]
		if !ok || seen[name] {
			continue
		}
		seen[name] = true
		path := f.FindSidecar(audioPath)
		if path == "" {
			continue
		}
		// #nosec G304 -- the user selected this audio file or its adjacent lyrics.
		file, err := os.Open(path)
		if err != nil {
			logger.Warn("open lyric file failed", "format", name, "path", path, "error", err)
			continue
		}
		data, err := f.Parse(lyricInput{file, ctx}, path)
		_ = file.Close()
		if canceled := ctx.Err(); canceled != nil {
			return nil, canceled
		}
		if err != nil {
			logger.Warn("lyric parse failed", "format", name, "path", path, "error", err)
			continue
		}
		if data == nil || len(data.Lines) == 0 {
			continue
		}
		data.Format = name
		data.Origin.Source = f.Source
		if data.Origin.Format == "" {
			data.Origin.Format = name
		}
		data.Path = path
		return data, nil
	}
	return nil, nil
}
