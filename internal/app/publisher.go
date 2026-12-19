package app

import (
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/ipc"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/logger"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
)

// ValidOpenLocation admits ordinary local files and valid HTTP(S) locations.
func ValidOpenLocation(path string) bool {
	if audiourl.IsHTTP(path) {
		_, ok := audiourl.Parse(path)
		return ok && !strings.ContainsFunc(path, unicode.IsSpace)
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

type publisher struct {
	loadingID               int
	preferences             *ipc.Preferences
	preferenceRevision      uint64
	server                  *ipc.Server
	session, revision, seek uint64
	desktop                 bool
	dir                     string
	last                    ipc.PlaybackState
	sent                    time.Time
}

func display(s playback.Snapshot) playback.Snapshot {
	if s.HasTrack && s.Artist == "" {
		s.Artist = "Unknown Artist"
	}
	return s
}

func (g *publisher) result(id, status, message string) {
	if id == "" {
		return
	}
	if err := g.server.SendTo(g.session, ipc.Message{Type: "result", RequestID: id, Status: status, Error: message}); err != nil {
		logger.Debug("IPC result unavailable", "err", err)
	}
}

func (g *publisher) push(s playback.Snapshot, force bool) {
	if s.Loading {
		g.loadingID = s.LoadID
	}
	state := GUIState(display(s), g.desktop, g.dir)
	last, discrete := g.last, state
	last.Position, discrete.Position = 0, 0
	now := time.Now()
	if !force && s.SeekRevision == g.seek && (state == g.last || last == discrete && now.Sub(g.sent) < 250*time.Millisecond) {
		return
	}
	frame := state
	frame.Revision = g.revision + 1
	if err := g.server.SendTo(g.session, ipc.Message{Type: "state", State: &frame}); err == nil {
		g.last, g.sent, g.seek, g.revision = state, now, s.SeekRevision, frame.Revision
	}
}

// Preferences publishes a copy of the current GUI settings. The host can
// replay it on get_state without consulting a concurrently edited draft.
func (h *Host) Preferences(session uint64, p ipc.Preferences) uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if session == 0 || session != h.gui.session {
		return 0
	}
	h.gui.preferences = &p
	return h.gui.refreshPreferences()
}

// PreferenceRevision identifies the most recent settings frame on this peer.
func (h *Host) PreferenceRevision() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.gui.preferenceRevision
}

func (g *publisher) refreshPreferences() uint64 {
	if g.preferences == nil {
		return 0
	}
	g.preferenceRevision++
	if err := g.server.SendTo(g.session, ipc.Message{Type: "preferences", Revision: g.preferenceRevision, Preferences: g.preferences}); err != nil {
		return 0
	}
	return g.preferenceRevision
}
