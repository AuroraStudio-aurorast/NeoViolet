package upnp

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

var errOwnership = errors.New("UPnP renderer is busy or another controller changed the track")

func parseTime(value string) (time.Duration, bool) {
	parts := strings.Split(value, ":")
	if len(parts) != 3 {
		return 0, false
	}
	h, err := strconv.ParseUint(parts[0], 10, 16)
	if err != nil {
		return 0, false
	}
	m, err := strconv.ParseUint(parts[1], 10, 8)
	if err != nil || m >= 60 {
		return 0, false
	}
	s, err := strconv.ParseFloat(parts[2], 64)
	if err != nil || !(s >= 0 && s < 60) {
		return 0, false
	}
	return time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(s*float64(time.Second)), true
}

func timestamp(pos time.Duration) string {
	sec := max(0, int64(pos/time.Second))
	return fmt.Sprintf("%02d:%02d:%02d", sec/3600, sec/60%60, sec%60)
}

func (r *renderer) state(ctx context.Context) (string, error) {
	reply, err := r.call(ctx, r.transport, "GetTransportInfo")
	if err != nil {
		return "", err
	}
	if reply["CurrentTransportStatus"] == "ERROR_OCCURRED" {
		return "", errors.New("UPnP renderer reported a playback error")
	}
	switch state := reply["CurrentTransportState"]; state {
	case "NO_MEDIA_PRESENT", "STOPPED", "TRANSITIONING", "PLAYING", "PAUSED_PLAYBACK":
		return state, nil
	default:
		return "", errors.New("unsupported UPnP transport state")
	}
}

func (r *renderer) position(ctx context.Context, stopped bool) (map[string]string, error) {
	fields, err := r.call(ctx, r.transport, "GetPositionInfo")
	if err != nil {
		return nil, err
	}
	if stopped || fields["TrackURI"] == "" || fields["TrackURI"] == "NOT_IMPLEMENTED" {
		media, err := r.call(ctx, r.transport, "GetMediaInfo")
		if err != nil {
			return nil, err
		}
		fields["TrackURI"] = media["CurrentURI"]
	}
	return fields, nil
}

func (p *player) owned(ctx context.Context) error {
	if p.owner.active != p {
		return errOwnership
	}
	return p.verifyURI(ctx)
}

// A stopped renderer can report the previous TrackURI until Play, even after
// SetAVTransportURI succeeds. CurrentURI identifies the selected resource.
func (p *player) verifyURI(ctx context.Context) error {
	fields, err := p.remote.call(ctx, p.remote.transport, "GetMediaInfo")
	if err != nil {
		return err
	}
	if fields["CurrentURI"] != p.track.stream.URL {
		return errOwnership
	}
	return nil
}

func (p *player) observe(ctx context.Context) error {
	state, err := p.remote.state(ctx)
	if err != nil {
		return err
	}
	if state == "TRANSITIONING" {
		return nil
	}
	previous := p.read()
	st := snapshot{duration: previous.duration, position: previous.elapsed(), at: time.Now()}
	if state != "NO_MEDIA_PRESENT" {
		fields, err := p.remote.position(ctx, state == "STOPPED")
		if err != nil {
			return err
		}
		if uri := fields["TrackURI"]; uri != p.track.stream.URL {
			if uri != "" {
				return errOwnership
			}
			// An EOS can occur between GetTransportInfo and GetPositionInfo.
			if state != "STOPPED" {
				state, err = p.remote.state(ctx)
				if err != nil {
					return err
				}
				if state != "STOPPED" && state != "NO_MEDIA_PRESENT" {
					return errOwnership
				}
			}
		}
		if d, ok := parseTime(fields["TrackDuration"]); ok && d > 0 {
			st.duration = d
		}
		if pos, ok := parseTime(fields["RelTime"]); ok {
			// Many renderers report whole seconds. Avoid moving lyrics backward
			// between consecutive samples of the same second.
			if state != "PLAYING" || pos > st.position || st.position-pos >= time.Second {
				st.position = pos
			}
		}
	}
	st.playing = state == "PLAYING"
	if state == "STOPPED" || state == "NO_MEDIA_PRESENT" {
		// AVTransport has no explicit EOF reason. Only advance with evidence
		// that the owned track ran to its end; an early stop is not EOF.
		if previous.playing && st.duration > 0 && max(previous.elapsed(), st.position) >= st.duration-min(750*time.Millisecond, st.duration/4) {
			st.ended = true
			st.position = st.duration
		} else {
			st.position = 0
		}
	}
	p.publish(st)
	return nil
}
