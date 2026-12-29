package upnp

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/format"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/pcm"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audio/render"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/media"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/media/metadata"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

type track struct {
	path     string
	tags     metadata.Info
	stream   *media.Stream
	didl     string
	duration time.Duration
}

// A missing ConnectionManager leaves capabilities unknown. A declared sink
// list only admits matching HTTP formats, including advertised MIME aliases.
func match(sink, ext string) string {
	for _, mime := range format.MIMETypes(ext) {
		if sink == "" {
			return mime
		}
		for _, entry := range strings.Split(sink, ",") {
			parts := strings.SplitN(strings.ToLower(strings.TrimSpace(entry)), ":", 4)
			if len(parts) != 4 || parts[0] != "http-get" {
				continue
			}
			if parts[2] == mime || parts[2] == "*" || parts[2] == "audio/*" && strings.HasPrefix(mime, "audio/") {
				return mime
			}
		}
	}
	return ""
}

func acquire(ctx context.Context, src playback.Source) (*media.Source, error) {
	if src.Data != nil {
		return media.Buffer(src.Path, src.Data)
	}
	if !audiourl.IsHTTP(src.Path) {
		info, err := os.Stat(src.Path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, errors.New("UPnP requires a regular media file")
		}
	}
	return media.Open(ctx, src.Path)
}

func (r *renderer) prepare(ctx context.Context, src playback.Source, opts pcm.Options) (*track, error) {
	var sink string
	if r.connection.URL != "" {
		response, err := r.call(ctx, r.connection, "GetProtocolInfo")
		if err != nil {
			return nil, err
		}
		sink = response["Sink"]
	}
	input, err := acquire(ctx, src)
	if err != nil {
		return nil, err
	}
	ext := format.DetectSource(input)
	if input.Remote && format.IsSyntheticFormat(ext) {
		_ = input.Close()
		return nil, errors.New("remote synthesis is unsupported")
	}
	t := &track{path: input.Path, tags: metadata.ForSource(input)}
	mime := match(sink, ext)
	if mime == "" || render.ExplicitSynthesis(ext, opts) || format.IsSyntheticFormat(ext) {
		mime = match(sink, ".wav")
		if mime == "" {
			_ = input.Close()
			return nil, fmt.Errorf("renderer does not advertise %s or PCM WAV over HTTP", ext)
		}
		input, err = render.WAV(ctx, input, opts, media.MaxBytes)
		if err != nil {
			return nil, fmt.Errorf("UPnP conversion: %w", err)
		}
		ext = ".wav"
	}
	if input.File() != nil {
		if info, err := format.ProbeFile(ctx, input.File().Name()); err == nil {
			t.duration = info.Duration
		}
	}
	t.stream, err = media.ServeRenderer(ctx, input, ext, mime, r.local, r.peer)
	if err != nil {
		return nil, err
	}
	t.didl, err = t.metadata(mime)
	if err != nil {
		_ = t.stream.Close()
		return nil, err
	}
	return t, nil
}

func (t *track) metadata(mime string) (string, error) {
	title := t.tags.Title
	if title == "" {
		title = filepath.Base(t.path)
	}
	item := struct {
		ID         string `xml:"id,attr"`
		Parent     string `xml:"parentID,attr"`
		Restricted string `xml:"restricted,attr"`
		Title      string `xml:"dc:title"`
		Class      string `xml:"upnp:class"`
		Artist     string `xml:"upnp:artist,omitempty"`
		Album      string `xml:"upnp:album,omitempty"`
		Resource   struct {
			Protocol string `xml:"protocolInfo,attr"`
			URI      string `xml:",chardata"`
		} `xml:"res"`
		XMLName xml.Name `xml:"item"`
	}{ID: "1", Parent: "0", Restricted: "1", Title: title, Class: "object.item.audioItem.musicTrack", Artist: t.tags.Artist, Album: t.tags.Album}
	item.Resource.Protocol = "http-get:*:" + mime + ":*"
	item.Resource.URI = t.stream.URL
	data, err := xml.Marshal(item)
	if err != nil {
		return "", err
	}
	return `<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/">` + string(data) + "</DIDL-Lite>", nil
}
