// Package audiourl handles HTTP(S) audio references without loading the player.
package audiourl

import (
	"net/url"
	"strings"
)

// IsHTTP recognizes malformed links too, so errors can be redacted.
func IsHTTP(raw string) bool {
	scheme, _, ok := strings.Cut(strings.TrimSpace(raw), "://")
	return ok && (strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https"))
}

// Parse accepts HTTP(S) URLs with a hostname.
func Parse(raw string) (*url.URL, bool) {
	if !IsHTTP(raw) {
		return nil, false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return nil, false
	}
	return u, true
}

// Sensitive flags credentials, queries, fragments and malformed HTTP(S) links.
func Sensitive(raw string) bool {
	if !IsHTTP(raw) {
		return false
	}
	u, ok := Parse(raw)
	return !ok || u.User != nil || u.RawQuery != "" || u.Fragment != ""
}

// Redact hides sensitive URL fields and leaves local paths intact.
func Redact(raw string) string {
	if !IsHTTP(raw) {
		return raw
	}
	u, ok := Parse(raw)
	if !ok {
		return "(invalid HTTP(S) URL)"
	}
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	u.RawFragment = ""
	return u.String()
}
