package ui

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/app/collection"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playlist"
)

type playlistState struct {
	collection.Playlists
	save *playlistSaveJob
}

type playlistsLoadedMsg = collection.PlaylistLoad

type playlistSaveJob struct {
	snapshot       []playlist.List
	editor         *pageEditor
	selectID       string
	added          []library.Track
	run            func() collection.PlaylistSave
	cursor         int
	quit           bool
	settingsQuit   bool
	originalID     string
	originalCursor int
}
type playlistSavedMsg struct {
	job *playlistSaveJob
	collection.PlaylistSave
}

func (m *Model) loadPlaylists() tea.Cmd {
	load := m.playlists.StartLoad()
	if load == nil {
		m.Info.Set("Saving playlist…", 90)
		return nil
	}
	return func() tea.Msg { return load() }
}

func (m *Model) applyPlaylists(msg playlistsLoadedMsg) {
	if m.exiting {
		return
	}
	selected := ""
	if list := m.selectedPlaylist(); list != nil {
		selected = list.ID
	}
	if m.playlists.FinishLoad(msg) {
		m.selectPlaylist(selected)
	}
}

func (m *Model) playlistsReady() bool {
	state := &m.playlists
	switch {
	case state.save != nil:
		m.Info.Set("Saving playlist…", 90)
	case !state.Loaded || state.Loading:
		m.Info.Set("Loading playlists…", 90)
	case state.LoadErr != nil:
		m.Error.Set("Playlists unavailable; repair playlists.json and press r to retry", 120)
	default:
		return true
	}
	return false
}
func (m *Model) selectedPlaylist() *playlist.List {
	if len(m.playlists.Lists) == 0 {
		return nil
	}
	index := max(0, min(m.pages.collection, len(m.playlists.Lists)-1))
	return &m.playlists.Lists[index]
}
func (m *Model) selectPlaylist(id string) {
	p := m.pages
	for i, list := range m.playlists.Lists {
		if list.ID == id {
			p.collection = i
			break
		}
	}
	p.collection = max(0, min(p.collection, len(m.playlists.Lists)-1))
	count := 0
	if list := m.selectedPlaylist(); list != nil {
		count = len(list.Tracks)
	}
	p.savedTrack = max(0, min(p.savedTrack, count-1))
}

// persistPlaylists takes ownership of snapshot. Unchanged track slices may be
// shared with the published state; all mutation paths copy before writing.
func (m *Model) persistPlaylists(snapshot []playlist.List, selected string, added []library.Track) tea.Cmd {
	if !m.playlistsReady() {
		return nil
	}
	job := &playlistSaveJob{snapshot: snapshot, selectID: selected, editor: m.pages.editor, cursor: m.pages.savedTrack}
	if list := m.selectedPlaylist(); list != nil {
		job.originalID = list.ID
	}
	job.originalCursor = m.pages.savedTrack
	job.added = added
	for _, track := range added {
		if audiourl.Sensitive(track.Path) {
			m.pages.confirmPlaylistSave = job
			return nil
		}
	}
	return m.startPlaylistSave(job)
}

func (m *Model) startPlaylistSave(job *playlistSaveJob) tea.Cmd {
	job.run = m.playlists.StartSave(job.snapshot, job.added)
	if job.run == nil {
		return nil
	}
	m.playlists.save = job
	m.Info.Set("Saving playlist…", 90)
	return func() tea.Msg { return playlistSavedMsg{job: job, PlaylistSave: job.run()} }
}
func (m *Model) finishPlaylistSave(msg playlistSavedMsg) tea.Cmd {
	state := &m.playlists
	if m.exiting || state.save != msg.job {
		return nil
	}
	currentID := ""
	if list := m.selectedPlaylist(); list != nil {
		currentID = list.ID
	}
	if !state.FinishSave(msg.PlaylistSave) {
		return nil
	}
	state.save = nil
	m.Info.Visible = false
	if msg.Err != nil {
		if m.configSave != nil {
			m.configSave.quit = false
		}
		m.Error.Set(fmt.Sprintf("Playlist save failed: %v", msg.Err), 180)
		return nil
	}
	selected, cursor := msg.job.selectID, msg.job.cursor
	if currentID != msg.job.originalID || m.pages.savedTrack != msg.job.originalCursor {
		selected, cursor = currentID, m.pages.savedTrack
	}
	m.pages.savedTrack = cursor
	m.selectPlaylist(selected)
	if msg.job.editor != nil && m.pages.editor == msg.job.editor {
		m.pages.editor = nil
	}
	m.Info.SetSuccess("Playlist saved", 90)
	if msg.job.quit {
		if msg.job.settingsQuit {
			return m.quitAfterSavedSettings()
		}
		_, cmd := runQuit(m, invocation{})
		return cmd
	}
	return nil
}
func (m *Model) flushPlaylistSave() {
	if job := m.playlists.save; job != nil {
		msg := playlistSavedMsg{job: job, PlaylistSave: job.run()}
		job.quit = false
		_ = m.finishPlaylistSave(msg)
	}
}
