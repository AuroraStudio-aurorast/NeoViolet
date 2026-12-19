package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/app/collection"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
)

type libraryScannedMsg struct {
	scan   *collection.Scan
	result library.Result
	err    error
}

type libraryProgressMsg struct {
	scan  *collection.Scan
	event collection.ScanEvent
}

func (m *Model) rescanLibrary() tea.Cmd {
	scan := m.scanner.Rescan(m.Config.Library.Roots, len(m.libraryTracks) == 0)
	m.scanning = scan != nil
	m.scanDone, m.scanTotal = 0, 0
	if scan == nil {
		m.scanIssues = []string{}
		m.installLibrary([]library.Track{})
		return nil
	}
	return readLibraryEvent(scan)
}

func readLibraryEvent(scan *collection.Scan) tea.Cmd {
	return func() tea.Msg {
		event, ok := scan.Next()
		if !ok {
			return nil
		}
		if event.Result != nil {
			return libraryScannedMsg{scan: scan, result: *event.Result, err: event.Err}
		}
		return libraryProgressMsg{scan: scan, event: event}
	}
}

func (m *Model) applyLibraryProgress(msg libraryProgressMsg) tea.Cmd {
	if m.exiting || !m.scanner.Current(msg.scan) {
		return nil
	}
	if msg.event.Tracks != nil {
		m.installLibrary(msg.event.Tracks)
	} else {
		m.scanDone, m.scanTotal = msg.event.Done, msg.event.Total
	}
	return readLibraryEvent(msg.scan)
}

func (m *Model) applyLibraryScan(msg libraryScannedMsg) tea.Cmd {
	if m.exiting || !m.scanner.Current(msg.scan) {
		return nil
	}
	m.scanner.Cancel()
	m.scanning = false
	if msg.err != nil {
		if msg.err != context.Canceled {
			m.Error.Set(fmt.Sprintf("Library scan: %v", msg.err), 90)
		}
		return nil
	}
	m.scanIssues = msg.result.Issues
	m.installLibrary(msg.result.Tracks)
	if len(m.scanIssues) > 0 {
		m.Info.Set(fmt.Sprintf("Library: %d files, %d scan issues (r to retry)", len(m.libraryTracks), len(m.scanIssues)), 120)
	}
	return nil
}
func (m *Model) installLibrary(tracks []library.Track) {
	selectedScope := "All tracks"
	if m.pages.scope >= 0 && m.pages.scope < len(m.pages.scopes) {
		selectedScope = m.pages.scopes[m.pages.scope]
	}
	m.libraryTracks = slices.Clone(tracks)
	m.librarySearch = make([]string, len(tracks))
	scopes := []string{"All tracks"}
	artists, albums := map[string]bool{}, map[string]bool{}
	for i, t := range tracks {
		// Normalize once per snapshot, not once per track for every filter edit.
		m.librarySearch[i] = strings.ToLower(t.Title + " " + t.Artist + " " + t.Album)
		if t.Format != "" && !slices.Contains(scopes, t.Format) {
			scopes = append(scopes, t.Format)
		}
		if t.Artist != "" {
			artists[t.Artist] = true
		}
		if t.Album != "" {
			albums[t.Album] = true
		}
	}
	slices.Sort(scopes[1:])
	m.pages.scopes = scopes
	m.pages.artists, m.pages.albums = len(artists), len(albums)
	m.pages.scope = max(0, slices.Index(scopes, selectedScope))
	m.refreshLibraryView()
}
func (m *Model) refreshLibraryView() {
	p := m.pages
	selected := ""
	if p.cursors[0] >= 0 && p.cursors[0] < len(p.visible) {
		selected = p.visible[p.cursors[0]].Path
	}
	p.visible = p.visible[:0]
	if len(p.scopes) == 0 {
		p.scopes = []string{"All tracks"}
	}
	query := strings.ToLower(p.filter)
	for i, t := range m.libraryTracks {
		if p.scope > 0 && t.Format != p.scopes[p.scope] {
			continue
		}
		if query != "" && !strings.Contains(m.librarySearch[i], query) {
			continue
		}
		p.visible = append(p.visible, t)
	}
	p.cursors[0] = max(0, min(p.cursors[0], len(p.visible)-1))
	for i, t := range p.visible {
		if t.Path == selected {
			p.cursors[0] = i
			break
		}
	}
}
