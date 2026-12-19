package ui

import (
	"errors"

	tea "charm.land/bubbletea/v2"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/media"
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
	d.Factory, d.Input, d.Volume = f, media.ReadStdin, cfg.DefaultVolume
	d.m = newModel(path, cfg, d)
	return d.m
}
func core(m *Model) *fixtureDriver { return m.driver.(*fixtureDriver) }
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
	return m.Update(d.Complete(c))
}

type shuffleState = queue.ShuffleState

const shuffleHistoryLimit = queue.ShuffleHistoryLimit

func queueIndex(entries []queueEntry, id uint64) int       { return queue.Index(entries, id) }
func (m *Model) newQueueEntry(t library.Track) queue.Entry { return m.session.NewEntry(t) }
func (m *Model) requestQueueLoad(entry queue.Entry, _ []queue.Entry, _ bool) tea.Cmd {
	return m.selectTracks(nil, queueIndex(m.session.Entries, entry.ID))
}
func (m *Model) advanceQueueAtEnd() tea.Cmd { return m.navigate(playback.Command{Kind: playback.Poll}) }
