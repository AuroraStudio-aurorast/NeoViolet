package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playlist"
)

func savedFixture(t *testing.T) *Model {
	t.Helper()
	m := queueFixture(t)
	cmd := m.loadPlaylists()
	if cmd == nil {
		t.Fatal("missing load")
	}
	_, _ = m.Update(cmd())
	m.UI.ActiveTab = 1
	return m
}
func playlistResult(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		t.Fatal("missing playlist command")
	}
	_, _ = m.Update(cmd())
}
func namePlaylist(t *testing.T, m *Model, name string) tea.Cmd {
	t.Helper()
	if m.pages.editor == nil {
		t.Fatal("missing name editor")
	}
	m.pages.editor.input.SetValue(name)
	return pageKey(m, tea.KeyEnter, "")
}
func TestSavedQueueCapturePublishesOnlyAfterDiskSuccess(t *testing.T) {
	m := savedFixture(t)
	track := m.pages.visible[0]
	m.appendQueue(track)
	m.appendQueue(track)
	pageKey(m, 's', "s")
	m.session.Entries[0].Track.Title = "Changed later"
	cmd := namePlaylist(t, m, "Evening, 雨")
	if len(m.playlists.Lists) != 0 || m.playlists.save == nil {
		t.Fatal("published before save")
	}
	playlistResult(t, m, cmd)
	got, err := playlist.Load(m.playlists.Path)
	if err != nil || len(got) != 1 || len(got[0].Tracks) != 2 || got[0].Tracks[0].Title != "A.wav" {
		t.Fatalf("did not save independent capture: %#v %v", got, err)
	}
	if m.pages.editor != nil {
		t.Fatal("editor remained after success")
	}
	// A fresh model reads persisted lists even with an empty library.
	other := newTestModel("", m.Config)
	playlistResult(t, other, other.loadPlaylists())
	if len(other.playlists.Lists) != 1 || other.playlists.Lists[0].Name != "Evening, 雨" {
		t.Fatal("restart lost list")
	}
}
func TestSavedCreateRenameReorderRemoveAndConfirmDelete(t *testing.T) {
	m := savedFixture(t)
	pageKey(m, 'v', "v")
	pageKey(m, 'c', "c")
	playlistResult(t, m, namePlaylist(t, m, "Empty"))
	id := m.playlists.Lists[0].ID
	pageKey(m, 'e', "e")
	playlistResult(t, m, namePlaylist(t, m, "Renamed"))
	if m.playlists.Lists[0].ID != id {
		t.Fatal("rename changed identity")
	}
	pageKey(m, tea.KeyEnter, "")
	if !m.pages.detail {
		t.Fatal("detail not opened")
	}
	m.appendQueue(m.pages.visible[0])
	m.appendQueue(m.pages.visible[1])
	playlistResult(t, m, pageKey(m, 'A', "A"))
	playlistResult(t, m, pageKey(m, 'J', "J"))
	if m.playlists.Lists[0].Tracks[0].Title != "B.wav" {
		t.Fatal("saved order unchanged")
	}
	playlistResult(t, m, pageKey(m, 'd', "d"))
	if len(m.playlists.Lists[0].Tracks) != 1 {
		t.Fatal("entry not removed")
	}
	pageKey(m, tea.KeyEscape, "")
	pageKey(m, 'd', "d")
	pageKey(m, tea.KeyEscape, "")
	if len(m.playlists.Lists) != 1 {
		t.Fatal("cancel deleted list")
	}
	pageKey(m, 'd', "d")
	playlistResult(t, m, pageKey(m, 'y', "y"))
	disk, err := playlist.Load(m.playlists.Path)
	if err != nil || len(disk) != 0 {
		t.Fatal("deletion not persisted")
	}
}
func TestSavedPlaybackAndAppendUseIndependentQueueIdentities(t *testing.T) {
	m := savedFixture(t)
	list, _ := playlist.New("A", m.pages.visible)
	m.playlists.Lists = []playlist.List{list}
	m.appendQueue(m.pages.visible[0])
	previous := m.session.Entries[0].ID
	m.session.Current = previous
	pageKey(m, 'v', "v")
	pageKey(m, 'a', "a")
	if len(m.session.Entries) != 4 || m.session.Current != previous || m.session.Entries[1].ID == previous {
		t.Fatal("append replaced audio or reused identities")
	}
	pageKey(m, tea.KeyEnter, "")
	pageKey(m, tea.KeyDown, "")
	cmd := pageKey(m, tea.KeyEnter, "")
	if cmd == nil || m.queueIntent.Track.Title != "B.wav" || len(m.session.Entries) != 4 {
		t.Fatal("detail selection did not request transactional queue load")
	}
	acceptQueueLoad(t, m)
	if len(m.session.Entries) != 3 || m.session.Current != m.session.Entries[1].ID {
		t.Fatal("saved sequence not accepted")
	}
}
func TestSavedWriteFailureRetainsOldStateAndNameForRetry(t *testing.T) {
	m := savedFixture(t)
	m.playlists.Path = t.TempDir()
	pageKey(m, 'v', "v")
	pageKey(m, 'c', "c")
	playlistResult(t, m, namePlaylist(t, m, "Retry me"))
	if len(m.playlists.Lists) != 0 || m.pages.editor == nil || m.pages.editor.input.Value() != "Retry me" || !m.Error.Visible {
		t.Fatal("failed save discarded name or published changes")
	}
	m.playlists.Path = filepath.Join(t.TempDir(), "playlists.json")
	playlistResult(t, m, pageKey(m, tea.KeyEnter, ""))
	if len(m.playlists.Lists) != 1 {
		t.Fatal("retry failed")
	}
}
func TestSavedCorruptStoreBlocksMutationAndRefreshRecovers(t *testing.T) {
	m := savedFixture(t)
	if err := os.MkdirAll(filepath.Dir(m.playlists.Path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.playlists.Path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	playlistResult(t, m, m.loadPlaylists())
	pageKey(m, 'v', "v")
	pageKey(m, 'c', "c")
	if m.pages.editor != nil || m.playlists.LoadErr == nil {
		t.Fatal("unreadable store editable")
	}
	data, _ := os.ReadFile(m.playlists.Path)
	if string(data) != "{" {
		t.Fatal("corrupt file overwritten")
	}
	if err := os.Remove(m.playlists.Path); err != nil {
		t.Fatal(err)
	}
	playlistResult(t, m, pageKey(m, 'r', "r"))
	pageKey(m, 'c', "c")
	playlistResult(t, m, namePlaylist(t, m, "Recovered"))
	if len(m.playlists.Lists) != 1 {
		t.Fatal("refresh failed to recover")
	}
}
func TestSavedStaleLoadsAndWritesCannotOverwriteNewerState(t *testing.T) {
	m := savedFixture(t)
	old := m.loadPlaylists()
	current := m.loadPlaylists()
	oldMsg := old()
	playlistResult(t, m, current)
	m.playlists.Lists = []playlist.List{{ID: "current", Name: "Current"}}
	_, _ = m.Update(oldMsg)
	if len(m.playlists.Lists) != 1 {
		t.Fatal("stale read replaced current data")
	}
	pageKey(m, 'v', "v")
	pageKey(m, 'e', "e")
	cmd := namePlaylist(t, m, "New")
	msg := cmd()
	_, _ = m.Update(msg)
	m.playlists.Lists[0].Name = "Later"
	_, _ = m.Update(msg)
	if m.playlists.Lists[0].Name != "Later" {
		t.Fatal("duplicate write completion reapplied")
	}
}
func TestSavedMissingReferenceSurvivesRefreshAndFailedPlayback(t *testing.T) {
	m := savedFixture(t)
	list, _ := playlist.New("Missing", []library.Track{{Path: filepath.Join(t.TempDir(), "gone.wav"), Title: "Gone"}})
	if err := playlist.Save(m.playlists.Path, []playlist.List{list}); err != nil {
		t.Fatal(err)
	}
	playlistResult(t, m, m.loadPlaylists())
	pageKey(m, 'v', "v")
	pageKey(m, tea.KeyEnter, "")
	body := stripANSI(renderContent(m, m.layoutPlan()))
	if !strings.Contains(body, "Missing") {
		t.Fatal("missing reference not marked")
	}
	m.appendQueue(m.pages.visible[0])
	previous := m.session.Entries[0].ID
	m.session.Current = previous
	cmd := pageKey(m, tea.KeyEnter, "")
	playlistResult(t, m, cmd)
	if len(m.playlists.Lists[0].Tracks) != 1 || m.session.Current != previous || len(m.session.Entries) != 1 {
		t.Fatal("missing playback destroyed store or queue")
	}
}
func TestSavedQuitWaitsForWriterAndFailedSaveCancelsQuit(t *testing.T) {
	m := savedFixture(t)
	pageKey(m, 'v', "v")
	pageKey(m, 'c', "c")
	cmd := namePlaylist(t, m, "Pending")
	if !m.confirmSettingsQuit() || m.exiting {
		t.Fatal("quit did not defer pending write")
	}
	_, quit := m.Update(cmd())
	if quit == nil || !m.exiting {
		t.Fatal("successful save did not complete deferred quit")
	}
	m = savedFixture(t)
	m.playlists.Path = t.TempDir()
	pageKey(m, 'v', "v")
	pageKey(m, 'c', "c")
	cmd = namePlaylist(t, m, "Failed")
	if !m.confirmSettingsQuit() {
		t.Fatal("quit not deferred")
	}
	playlistResult(t, m, cmd)
	if m.exiting || m.pages.editor == nil {
		t.Fatal("failed save quit without retaining retry")
	}
}
func TestSavedScrollingAndMinimumLayouts(t *testing.T) {
	m := savedFixture(t)
	m.pages.saved = true
	for range 25 {
		list, _ := playlist.New("Collection 雨", []library.Track{{Path: "/missing.wav", Title: "Track 雨"}})
		m.playlists.Lists = append(m.playlists.Lists, list)
	}
	pageKey(m, 'G', "G")
	if m.pages.collection != 24 {
		t.Fatal("collection cursor clamped to sample length")
	}
	for _, size := range [][2]int{{120, 30}, {80, 24}, {68, 17}} {
		m.UI.Width, m.UI.Height = size[0], size[1]
		for _, detail := range []bool{false, true} {
			m.pages.detail = detail
			plan := m.layoutPlan()
			frame := renderContent(m, plan)
			if !strings.Contains(stripANSI(frame), "Collection") {
				t.Fatal("selected list not visible")
			}
			if lipgloss.Height(frame) != plan.ContentHeight {
				t.Fatal("height overflow")
			}
			for _, row := range strings.Split(frame, "\n") {
				if lipgloss.Width(row) != plan.ContentWidth {
					t.Fatal("width overflow")
				}
			}
		}
	}
}

func TestSavedReorderFollowsMovedTrackAfterSuccessfulSave(t *testing.T) {
	m := savedFixture(t)
	list, _ := playlist.New("Order", m.pages.visible)
	m.playlists.Lists = []playlist.List{list}
	m.pages.saved = true
	m.pages.detail = true
	cmd := pageKey(m, 'J', "J")
	if m.pages.savedTrack != 0 {
		t.Fatal("cursor moved before disk success")
	}
	playlistResult(t, m, cmd)
	if m.pages.savedTrack != 1 {
		t.Fatal("cursor did not follow reordered track")
	}
	playlistResult(t, m, pageKey(m, 'd', "d"))
	if m.playlists.Lists[0].Tracks[0].Title != "B.wav" || len(m.playlists.Lists[0].Tracks) != 2 {
		t.Fatal("remove targeted wrong track after reorder")
	}
}
func TestSavedTransientQueueCannotBePersisted(t *testing.T) {
	m := savedFixture(t)
	m.appendQueue(library.Track{Path: "stdin", Title: "stdin"})
	pageKey(m, 's', "s")
	if cmd := namePlaylist(t, m, "Pipe"); cmd != nil || m.playlists.save != nil || !m.Error.Visible {
		t.Fatal("stdin saved as durable track")
	}
	if _, err := os.Stat(m.playlists.Path); !os.IsNotExist(err) {
		t.Fatal("invalid reference created store")
	}
}

func TestSavedCleanupFinishesWriterEvenBeforeCommandStarts(t *testing.T) {
	m := savedFixture(t)
	pageKey(m, 'v', "v")
	pageKey(m, 'c', "c")
	cmd := namePlaylist(t, m, "Shutdown")
	path := m.playlists.Path
	m.Close()
	disk, err := playlist.Load(path)
	if err != nil || len(disk) != 1 || disk[0].Name != "Shutdown" {
		t.Fatalf("shutdown lost write: %v %v", disk, err)
	}
	_, _ = m.Update(cmd())
	if m.playlists.save != nil {
		t.Fatal("late completion resurrected job")
	}
}

func TestSavedAppendDoesNotReportSuccessThenDisappearDuringQueueReplacement(t *testing.T) {
	m := savedFixture(t)
	list, _ := playlist.New("A", m.pages.visible)
	m.playlists.Lists = []playlist.List{list}
	m.pages.saved = true
	m.appendQueue(m.pages.visible[0])
	pageKey(m, 'P', "P")
	pageKey(m, 'a', "a")
	if len(m.session.Entries) != 1 || !strings.Contains(m.Info.Message, "Wait") {
		t.Fatal("append reported success against queue that will be replaced")
	}
	acceptQueueLoad(t, m)
	pageKey(m, 'a', "a")
	if len(m.session.Entries) != 6 {
		t.Fatal("append did not resume after accepted load")
	}
}

func TestSavedWriteCompletionPreservesNewerNavigation(t *testing.T) {
	m := savedFixture(t)
	first, _ := playlist.New("First", m.pages.visible)
	second, _ := playlist.New("Second", m.pages.visible)
	m.playlists.Lists = []playlist.List{first, second}
	m.pages.saved = true
	m.pages.detail = true
	cmd := pageKey(m, 'J', "J")
	pageKey(m, tea.KeyEscape, "")
	pageKey(m, tea.KeyDown, "")
	playlistResult(t, m, cmd)
	if m.pages.collection != 1 || m.selectedPlaylist().Name != "Second" {
		t.Fatal("save completion overrode newer collection selection")
	}
}
func TestSavedPendingReplacementAlsoRejectsHomeAppend(t *testing.T) {
	m := savedFixture(t)
	m.UI.ActiveTab = 0
	pageKey(m, tea.KeyEnter, "")
	pageKey(m, 'a', "a")
	if len(m.session.Entries) != 0 || !strings.Contains(m.Info.Message, "Wait") {
		t.Fatal("home append silently queued into soon-to-be-replaced session")
	}
	acceptQueueLoad(t, m)
	pageKey(m, 'a', "a")
	if len(m.session.Entries) != 4 {
		t.Fatal("Home append did not resume after load")
	}
}

func TestSavedWriteFailureCancelsConcurrentSaveAndQuit(t *testing.T) {
	for _, playlistFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "settings-first", true: "playlist-first"}[playlistFirst], func(t *testing.T) {
			m := savedFixture(t)
			list, _ := playlist.New("Existing", m.pages.visible)
			m.playlists.Lists = []playlist.List{list}
			m.pages.saved = true
			m.playlists.Path = t.TempDir()
			playlistCmd := m.changePlaylist("remove", 0)
			settingsCmd := m.saveSettings(true)
			if playlistFirst {
				playlistResult(t, m, playlistCmd)
				_, quit := m.Update(settingsCmd())
				if quit != nil {
					t.Fatal("settings quit after failed playlist save")
				}
			} else {
				_, quit := m.Update(settingsCmd())
				if quit != nil {
					t.Fatal("settings quit before pending playlist save finished")
				}
				playlistResult(t, m, playlistCmd)
			}
			if m.exiting || !m.Error.Visible || len(m.playlists.Lists[0].Tracks) != 3 {
				t.Fatal("failed playlist write was lost on save-and-quit")
			}
		})
	}
}

func TestSavedRemoteSourcesAreRedactedOnlyForDisplay(t *testing.T) {
	m := savedFixture(t)
	// #nosec G101 -- deliberately fake credentials exercise presentation redaction.
	url := "HTTPS://user:password@audio.test/a.mp3?token=private-secret"
	list := playlist.List{ID: "remote", Name: "Online", Tracks: []library.Track{{Path: url}}}
	m.playlists.Lists = []playlist.List{list}
	if err := playlist.Save(m.playlists.Path, m.playlists.Lists); err != nil {
		t.Fatal(err)
	}
	playlistResult(t, m, m.loadPlaylists())
	if issue := m.playlists.Unavailable[url]; issue != "" {
		t.Fatalf("remote URL marked unavailable: %s", issue)
	}
	m.pages.collection = 0
	m.pages.saved = true
	m.pages.detail = true
	c := newPageCanvas(180, 24, m)
	m.renderCollections(c, true)
	display := c.String()
	for _, secret := range []string{"user:", "password", "private-secret", "token="} {
		if strings.Contains(display, secret) {
			t.Fatalf("playlist display exposes %s", secret)
		}
	}
	if m.playlists.Lists[0].Tracks[0].Path != url {
		t.Fatal("redaction changed operational URL")
	}
}

func TestPlaylistPrivateURLConfirmation(t *testing.T) {
	for _, appendQueue := range []bool{false, true} {
		m := savedFixture(t)
		if appendQueue {
			pageKey(m, 'v', "v")
			pageKey(m, 'c', "c")
			playlistResult(t, m, namePlaylist(t, m, "Online"))
		}
		track := m.pages.visible[0]
		track.Path = "https://user:private@example.test/song?token=signed-value#part"
		m.appendQueue(track)
		request := func() tea.Cmd {
			if appendQueue {
				return pageKey(m, 'A', "A")
			}
			if m.pages.editor == nil {
				pageKey(m, 's', "s")
			}
			return namePlaylist(t, m, "Online")
		}
		if request() != nil || m.playlists.save != nil {
			t.Fatal("started saving a private URL without confirmation")
		}
		view := renderTabPage(m, layoutPlan{ContentInnerW: 70, ContentInnerH: 10})
		if !strings.Contains(view, "plain text") || strings.Contains(view, "private") || strings.Contains(view, "signed-value") {
			t.Fatalf("missing warning or exposed credentials: %s", view)
		}
		pageKey(m, tea.KeyEsc, "")
		if m.playlists.save != nil || (!appendQueue && m.pages.editor == nil) {
			t.Fatal("cancel saved the URL or discarded the name editor")
		}
		request()
		playlistResult(t, m, pageKey(m, 'y', "y"))
		got, err := playlist.Load(m.playlists.Path)
		if err != nil || len(got) != 1 || len(got[0].Tracks) != 1 || got[0].Tracks[0].Path != track.Path {
			t.Fatalf("confirmed save did not preserve source: %v", err)
		}
	}
}
