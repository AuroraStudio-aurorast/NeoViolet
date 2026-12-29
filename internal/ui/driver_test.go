package ui

import (
	"errors"

	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/app"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/backend"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/ipc"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/media"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/mediactl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playback/queue"
)

// Fixtures drive the real serial controller with a manual clock and manually
// scheduled work, so a test can choose any order for late results and inputs.
type fixtureDriver struct {
	playback.Controller
	m *Model
}

func newFixture(path string, cfg *config.Config, f playback.PlayerFactory) *Model {
	d := &fixtureDriver{}
	d.Backend, d.Resolve = "beep", backend.Factory
	d.Factory, d.Input, d.Volume = f, media.ReadStdin, cfg.DefaultVolume
	d.m = newModel(path, cfg, app.NewHost(d))
	return d.m
}
func core(m *Model) *fixtureDriver { return m.host.Driver().(*fixtureDriver) }
func mountPlayer(m *Model, p playback.Player) {
	d := core(m)
	d.Player = p
	m.Audio.HasTrack = p != nil
	if p != nil {
		m.Audio.Path = p.Path()
		m.Audio.Duration = p.Duration()
		m.Audio.Cover = p.CoverImage()
	}
	m.Audio.EffectsAvailable = d.Controller.Snapshot().EffectsAvailable
	m.Audio.EffectsRate = d.Controller.Snapshot().EffectsRate
}
func (d *fixtureDriver) seed() {
	m := d.m
	if m == nil {
		return
	}
	d.List, d.Intent = m.session, m.queueIntent
	d.LoadID, d.TrackID = m.loadGeneration, m.activeGeneration
	d.Volume, d.Duration, d.Elapsed, d.IsPlaying = m.Audio.Volume, m.Audio.Duration, m.Audio.Elapsed, m.Audio.IsPlaying
	d.Effects = m.pages.effects
}
func (d *fixtureDriver) Submit(cmd playback.Command) playback.Result {
	d.seed()
	r := d.Controller.Submit(cmd)
	if r.Snapshot.HasTrack && r.Snapshot.Path == "" {
		r.Snapshot.Path, r.Snapshot.Cover = d.m.Audio.Path, d.m.Audio.Cover
	}
	return r
}
func (d *fixtureDriver) Queue() (queue.Queue, *queue.Intent) { return d.List, d.Intent }

type AudioLoadedMsg = playback.Completion
type AudioLoadFailedMsg struct {
	Message           string
	Timer, Generation int
}

func deliver(m *Model, msg tea.Msg) (tea.Model, tea.Cmd) {
	var c *playback.Completion
	switch v := msg.(type) {
	case mediactl.Command:
		return dispatchMedia(m, v)
	case LoadTrackMsg:
		model, cmd := m.Update(v)
		m.host.Observe(playback.Result{Event: playback.Loading, Snapshot: core(m).Snapshot()})
		return model, cmd
	case AudioLoadedMsg:
		c = &v
		if c.Pending != nil {
			c.Pending.Deliver(c.Player)
		}
	case *playback.Completion:
		c = v
	case AudioLoadFailedMsg:
		c = &playback.Completion{Generation: v.Generation, Err: errors.New(v.Message)}
	default:
		return m.Update(msg)
	}
	d := core(m)
	d.seed()
	r := d.Complete(c)
	m.host.Observe(r)
	return m.Update(r)
}

type shuffleState = queue.ShuffleState

const shuffleHistoryLimit = queue.ShuffleHistoryLimit

func queueIndex(entries []queueEntry, id uint64) int       { return queue.Index(entries, id) }
func (m *Model) newQueueEntry(t library.Track) queue.Entry { return m.session.NewEntry(t) }
func (m *Model) requestQueueLoad(entry queue.Entry, _ []queue.Entry, _ bool) tea.Cmd {
	return m.selectTracks(nil, queueIndex(m.session.Entries, entry.ID))
}
func (m *Model) advanceQueueAtEnd() tea.Cmd { return m.navigate(playback.Command{Kind: playback.Poll}) }

func (d *fixtureDriver) Snapshot() playback.Snapshot {
	s := d.Controller.Snapshot()
	if d.m != nil && s.HasTrack && s.Path == "" {
		s.Title, s.Path, s.Artist, s.Album = d.m.Audio.CurrentSong, d.m.Audio.Path, d.m.Audio.Artist, d.m.Audio.Album
	}
	return s
}

func dispatchMedia(m *Model, c mediactl.Command) (tea.Model, tea.Cmd) {
	d := core(m)
	d.seed()
	m.configurePlayback()
	r := m.host.Media(c)
	m.syncVolume()
	m.project(r.Snapshot)
	return m, m.submission(r, false)
}

func dispatchWire(m *Model, event ipc.Event) {
	core(m).seed()
	if r, ok := m.host.HandleIPC(event); ok {
		if r.Err == nil {
			m.syncVolume()
			m.project(r.Snapshot)
			m.submission(r, false)
		}
		return
	}
	m.Update(event)
}
