package audiourl

import "testing"

func TestAudioURLs(t *testing.T) {
	const plain = "https://example.test/song"
	for _, tc := range []struct {
		raw, display             string
		remote, valid, sensitive bool
	}{
		{"song.wav", "song.wav", false, false, false},
		{"ftp://example.test/song", "ftp://example.test/song", false, false, false},
		{"HtTpS://example.test/song", plain, true, true, false},
		{"https://user@example.test/song", plain, true, true, true},
		{plain + "?token=example", plain, true, true, true},
		{plain + "#part", plain, true, true, true},
		{plain + "%zz?token=example", "(invalid HTTP(S) URL)", true, false, true},
		{"https://:8080/song", "(invalid HTTP(S) URL)", true, false, true},
	} {
		_, valid := Parse(tc.raw)
		if IsHTTP(tc.raw) != tc.remote || valid != tc.valid || Sensitive(tc.raw) != tc.sensitive || Redact(tc.raw) != tc.display {
			t.Errorf("unexpected handling of %q", tc.raw)
		}
	}
}
