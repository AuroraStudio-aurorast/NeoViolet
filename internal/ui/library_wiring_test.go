package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/mediactl"
)

func queueFixture(t *testing.T) *Model {
	t.Helper()
	m := wiredSettingsModel(t)
	m.UI.ActiveTab = 0
	tracks := []library.Track{}
	for _, name := range []string{"A.wav", "B.wav", "C.wav"} {
		tracks = append(tracks, library.Track{Path: filepath.Join(t.TempDir(), name), Title: name, Format: "WAV", Duration: time.Second})
	}
	m.installLibrary(tracks)
	return m
}
func acceptQueueLoad(t *testing.T, m *Model) {
	t.Helper()
	intent := m.queueIntent
	if intent == nil {
		t.Fatal("missing queue intent")
	}
	player := &mockPlayer{path: intent.Track.Path, duration: time.Second}
	_, _ = deliver(m, AudioLoadedMsg{Player: player, Path: intent.Track.Path, Generation: m.loadGeneration})
}
func TestLibraryQueueCommitsOnlyAcceptedLoadAndChainsPendingNext(t *testing.T) {
	m := queueFixture(t)
	cmd := pageKey(m, tea.KeyEnter, "")
	if cmd == nil || m.session.Current != 0 || len(m.session.Entries) != 0 {
		t.Fatal("request prematurely committed queue")
	}
	acceptQueueLoad(t, m)
	if len(m.session.Entries) != 3 || m.session.Current != m.session.Entries[0].ID {
		t.Fatal("accepted selection did not install visible sequence")
	}
	pageKey(m, '>', ">")
	pageKey(m, '>', ">")
	if m.queueIntent.Track.Title != "C.wav" {
		t.Fatal("pending Next restarted from accepted track")
	}
	acceptQueueLoad(t, m)
	if m.session.Current != m.session.Entries[2].ID {
		t.Fatal("loaded target did not become current entry")
	}
}
func TestLibraryScanStaleResultAndRescanDoNotResetQueue(t *testing.T) {
	m := queueFixture(t)
	pageKey(m, tea.KeyEnter, "")
	acceptQueueLoad(t, m)
	previous := m.session.Current
	old := m.scanner.Rescan([]string{t.TempDir()}, true)
	m.scanner.Rescan([]string{t.TempDir()}, true)
	defer m.scanner.Cancel()
	_, _ = m.Update(libraryScannedMsg{scan: old, result: library.Result{Tracks: []library.Track{{Title: "stale"}}}})
	if m.libraryTracks[0].Title == "stale" {
		t.Fatal("stale scan installed")
	}
	m.installLibrary([]library.Track{})
	if m.session.Current != previous || len(m.session.Entries) != 3 {
		t.Fatal("rescan rewrote queue")
	}
}
func TestLibraryMediaKeysUseQueueNotSeek(t *testing.T) {
	m := queueFixture(t)
	pageKey(m, tea.KeyEnter, "")
	acceptQueueLoad(t, m)
	player := core(m).Player.(*mockPlayer)
	_, cmd := handleMediaCtlCmd(m, MediaCtlMsg{Command: mediactl.Command{Type: mediactl.CmdNext}})
	if cmd == nil || m.queueIntent.Track.Title != "B.wav" || player.seekCalled {
		t.Fatal("media Next did not navigate queue")
	}
}
func TestLibraryScanCancellationDoesNotReplaceExistingSnapshot(t *testing.T) {
	m := queueFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	scan := m.scanner.Rescan([]string{t.TempDir()}, false)
	_, _ = m.Update(libraryScannedMsg{scan: scan, err: ctx.Err()})
	if len(m.libraryTracks) != 3 {
		t.Fatal("canceled scan discarded previous snapshot")
	}
}

type endedPlayer struct {
	mockPlayer
	ended bool
	err   error
}

func (p *endedPlayer) PlaybackEnd() (bool, error) { return p.ended, p.err }
func TestLibraryQueueAdvancesOnceAndStopsOnError(t *testing.T) {
	m := queueFixture(t)
	pageKey(m, tea.KeyEnter, "")
	acceptQueueLoad(t, m)
	p := &endedPlayer{mockPlayer: mockPlayer{playing: true}, ended: true}
	mountPlayer(m, p)
	m.Audio.IsPlaying = true
	cmd := m.advanceQueueAtEnd()
	if cmd == nil || m.queueIntent.Track.Title != "B.wav" {
		t.Fatal("EOF did not request next")
	}
	generation := m.loadGeneration
	if m.advanceQueueAtEnd() != nil || m.loadGeneration != generation {
		t.Fatal("EOF requested twice")
	}
	core(m).Pending.Cancel()
	core(m).Pending = nil
	m.Loading = false
	m.queueIntent = nil
	p.ended = false
	_, _ = core(m).PollEnd()
	p.ended = true
	m.Audio.IsPlaying = true
	p.err = errors.New("decode failed")
	if m.advanceQueueAtEnd() != nil || !m.Error.Visible {
		t.Fatal("decoder error skipped to next track")
	}
}
func TestLibraryQueueAdvancesWhenAudioStateAlreadyStopped(t *testing.T) {
	m := queueFixture(t)
	pageKey(m, tea.KeyEnter, "")
	acceptQueueLoad(t, m)
	p := &endedPlayer{mockPlayer: mockPlayer{playing: false}, ended: true}
	mountPlayer(m, p)
	m.Audio.IsPlaying = false
	cmd := m.advanceQueueAtEnd()
	if cmd == nil || m.queueIntent.Track.Title != "B.wav" {
		t.Fatal("EOF did not request next after audio state stopped")
	}
}

func TestLibraryQueueFailureAndSupersededLoadKeepAcceptedIdentity(t *testing.T) {
	m := queueFixture(t)
	pageKey(m, tea.KeyEnter, "")
	acceptQueueLoad(t, m)
	accepted := m.session.Current
	pageKey(m, '>', ">")
	older := m.loadGeneration
	pageKey(m, '>', ">")
	stale := &mockPlayer{}
	_, _ = deliver(m, AudioLoadedMsg{Generation: older, Player: stale, Path: "stale.wav"})
	if !stale.closeCalled || m.session.Current != accepted {
		t.Fatal("superseded result changed queue")
	}
	_, _ = deliver(m, AudioLoadFailedMsg{Generation: m.loadGeneration, Message: "bad", Timer: 90})
	if m.queueIntent != nil || m.session.Current != accepted || core(m).Player == nil {
		t.Fatal("failed replacement changed accepted queue")
	}
}
func TestLibraryQueueDuplicateIdentityRemovalAndUndo(t *testing.T) {
	m := queueFixture(t)
	track := m.pages.visible[0]
	m.appendQueue(track)
	m.appendQueue(track)
	if m.session.Entries[0].ID == m.session.Entries[1].ID {
		t.Fatal("duplicate paths share queue identity")
	}
	m.session.Current = m.session.Entries[0].ID
	m.pages.cursors[1] = 0
	m.removeQueueEntry()
	if m.session.Current != 0 || m.session.DetachedNext != m.session.Entries[0].ID {
		t.Fatal("removing current entry lost next identity")
	}
	m.undoQueueRemoval()
	if len(m.session.Entries) != 2 {
		t.Fatal("undo failed")
	}
}
func TestLibraryRootsStayStructuredAndTriggerScanAfterSave(t *testing.T) {
	m := wiredSettingsModel(t)
	first := t.TempDir()
	second := filepath.Join(t.TempDir(), "space, 雨")
	if err := os.Mkdir(second, 0700); err != nil {
		t.Fatal(err)
	}
	field := settingIndex(m, "Music folders")
	if err := m.pages.addLibraryRoot(field, first); err != nil {
		t.Fatal(err)
	}
	if err := m.pages.addLibraryRoot(field, second); err != nil {
		t.Fatal(err)
	}
	if len(m.Config.Library.Roots) != 0 || len(m.pages.draft.Library.Roots) != 2 {
		t.Fatal("roots draft aliased applied config")
	}
	cmd := pageKey(m, 's', "s")
	_, scan := m.Update(cmd())
	if len(m.Config.Library.Roots) != 2 || m.Config.Library.Roots[1] != second || scan == nil || !m.scanning {
		t.Fatal("saved roots did not start scan")
	}
	m.scanner.Cancel()
}

func TestLibraryDirectoryPickerAddsCommaPathToDraft(t *testing.T) {
	m := wiredSettingsModel(t)
	parent := t.TempDir()
	dir := filepath.Join(parent, "music, 雨")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	index := settingIndex(m, "Music folders")
	m.pages.cursors[3] = index
	pageKey(m, tea.KeyEnter, "")
	if !m.pages.rootEditor {
		t.Fatal("root editor did not open")
	}
	browserResult(t, m, m.openFileBrowser("directory", index, parent))
	browserResult(t, m, pageKey(m, tea.KeyEnter, ""))
	browserResult(t, m, pageKey(m, 's', "s"))
	if m.pages.browser != nil || len(m.pages.draft.Library.Roots) != 1 || m.pages.draft.Library.Roots[0] != dir || len(m.Config.Library.Roots) != 0 {
		t.Fatal("directory selection was not structured draft data")
	}
	pageKey(m, tea.KeyEscape, "")
	cmd := pageKey(m, 's', "s")
	_, _ = m.Update(cmd())
	m.scanner.Cancel()
	loaded, err := config.Load()
	if err != nil || len(loaded.Library.Roots) != 1 || loaded.Library.Roots[0] != dir {
		t.Fatal("roots lost after restart")
	}
}
func TestLibraryScanProgressCompletesAfterChangingTab(t *testing.T) {
	m := wiredSettingsModel(t)
	root := t.TempDir()
	m.Config.Library.Roots = []string{root}
	if err := os.WriteFile(filepath.Join(root, "track.wav"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := m.rescanLibrary()
	m.UI.ActiveTab = 2
	m.UI.Focus = FocusFooter
	for cmd != nil {
		msg := cmd()
		_, cmd = m.Update(msg)
	}
	if m.scanning || len(m.libraryTracks) != 1 || len(m.scanIssues) != 1 {
		t.Fatal("scan result was lost on a different page")
	}
}

func TestLibraryRemovingPendingTargetRetainsSuccessorAfterAcceptance(t *testing.T) {
	m := queueFixture(t)
	pageKey(m, tea.KeyEnter, "")
	acceptQueueLoad(t, m)
	pageKey(m, '>', ">")
	m.pages.cursors[1] = 1
	m.removeQueueEntry()
	acceptQueueLoad(t, m)
	if m.session.Current != 0 || m.session.DetachedNext != m.session.Entries[1].ID {
		t.Fatal("pending removal lost successor")
	}
	if m.stepQueue(1) == nil || m.queueIntent.Track.Title != "C.wav" {
		t.Fatal("cannot advance after removed target accepted")
	}
}
func TestLibraryDraftRevertedPathsAndIntegersAreClean(t *testing.T) {
	m := wiredSettingsModel(t)
	i := settingIndex(m, "Seek step")
	if err := m.pages.setDraftField(i, "13"); err != nil {
		t.Fatal(err)
	}
	if m.pages.dirty {
		t.Fatal("unchanged integer remained dirty")
	}
	i = settingIndex(m, "Music folders")
	if err := m.pages.addLibraryRoot(i, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if m.pages.settings[i].value != "1 folders" {
		t.Fatal("folder count does not display typed roots")
	}
	if err := m.pages.applyDraftValue(i, []string{}); err != nil {
		t.Fatal(err)
	}
	if m.pages.dirty {
		t.Fatal("empty roots differ from empty baseline")
	}
}
func TestLibraryQueueCanFinishAgainAfterRewind(t *testing.T) {
	m := queueFixture(t)
	pageKey(m, tea.KeyEnter, "")
	acceptQueueLoad(t, m)
	p := &endedPlayer{mockPlayer: mockPlayer{playing: true}, ended: true}
	mountPlayer(m, p)
	m.Audio.IsPlaying = true
	_, _ = core(m).PollEnd()
	p.ended = false
	_ = m.advanceQueueAtEnd()
	p.ended = true
	if m.advanceQueueAtEnd() == nil {
		t.Fatal("rewound playback could not advance at its second end")
	}
}

func TestLibraryNextAfterDeletingPendingTargetUsesItsSuccessor(t *testing.T) {
	m := queueFixture(t)
	pageKey(m, tea.KeyEnter, "")
	acceptQueueLoad(t, m)
	pageKey(m, '>', ">")
	m.pages.cursors[1] = 1
	m.removeQueueEntry()
	if m.stepQueue(1) == nil || m.queueIntent.Track.Title != "C.wav" {
		t.Fatal("pending removed target blocked Next")
	}
}

func TestLibraryCompletionRearmsOnReplayWithoutAnIntermediateTick(t *testing.T) {
	m := queueFixture(t)
	pageKey(m, tea.KeyEnter, "")
	acceptQueueLoad(t, m)
	p := &endedPlayer{mockPlayer: mockPlayer{playing: false}, ended: true}
	mountPlayer(m, p)
	_, _ = core(m).PollEnd()
	m.Audio.IsPlaying = false
	if err := core(m).SetPlaying(true); err != nil {
		t.Fatal(err)
	}
	if m.advanceQueueAtEnd() == nil {
		t.Fatal("fast replay ended before the next tick and kept the previous EOF guard")
	}
}

func TestLibraryAcceptedPlaybackFillsUnknownQueueDuration(t *testing.T) {
	m := queueFixture(t)
	m.pages.visible[0].Duration = 0
	pageKey(m, tea.KeyEnter, "")
	acceptQueueLoad(t, m)
	if m.session.Entries[0].Track.Duration != time.Second {
		t.Fatal("accepted duration was not projected into queue")
	}
}
