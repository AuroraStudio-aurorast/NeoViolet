package collection

import (
	"maps"
	"os"
	"path/filepath"
	"sync"

	"github.com/AuroraStudio-aurorast/neoviolet/internal/audiourl"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/config"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/library"
	"github.com/AuroraStudio-aurorast/neoviolet/internal/playlist"
)

// Playlists publishes immutable snapshots on the event loop. Only the tasks
// returned by StartLoad and StartSave run on worker goroutines.
type Playlists struct {
	Lists           []playlist.List
	Unavailable     map[string]string
	Path            string
	LoadErr         error
	Loading, Loaded bool
	generation      uint64
	saving          bool
}

// PlaylistLoad carries the result of one reload.
type PlaylistLoad struct {
	generation  uint64
	lists       []playlist.List
	unavailable map[string]string
	path        string
	err         error
}

// StartLoad supersedes older loads. A pending writer blocks reloads.
func (p *Playlists) StartLoad() func() PlaylistLoad {
	if p.saving {
		return nil
	}
	p.generation++
	p.Loading = true
	generation := p.generation
	return func() PlaylistLoad {
		dir, err := config.Dir()
		result := PlaylistLoad{generation: generation, err: err}
		if err == nil {
			result.path = filepath.Join(dir, "playlists.json")
			result.lists, result.err = playlist.Load(result.path)
			if result.err == nil {
				fillPlaylistDurations(result.lists)
				result.unavailable = playlistAvailability(result.lists)
			}
		}
		return result
	}
}

// FinishLoad returns true if a new snapshot was installed. A failed reload
// retains the previous snapshot and blocks edits until the next successful load.
func (p *Playlists) FinishLoad(result PlaylistLoad) bool {
	if !p.Loading || p.generation != result.generation {
		return false
	}
	p.Loading, p.Loaded = false, true
	p.Path, p.LoadErr = result.path, result.err
	if result.err != nil {
		return false
	}
	p.Lists, p.Unavailable = result.lists, result.unavailable
	return true
}

// PlaylistSave carries the result of a serialized write.
type PlaylistSave struct {
	generation  uint64
	lists       []playlist.List
	unavailable map[string]string
	Err         error
}

// StartSave takes ownership of snapshot. A shutdown flush and an async worker
// may run the same task concurrently and will share one disk write.
func (p *Playlists) StartSave(snapshot []playlist.List, added []library.Track) func() PlaylistSave {
	if p.saving || !p.Loaded || p.Loading || p.LoadErr != nil {
		return nil
	}
	p.generation++
	p.saving = true
	generation, path, previous, unavailable := p.generation, p.Path, p.Lists, p.Unavailable
	return sync.OnceValue(func() PlaylistSave {
		result := PlaylistSave{generation: generation, lists: snapshot, Err: playlist.Save(path, snapshot)}
		if result.Err == nil {
			result.unavailable = playlistAddedAvailability(previous, added, unavailable)
		}
		return result
	})
}

// FinishSave consumes a completion once, publishing only successful writes.
func (p *Playlists) FinishSave(result PlaylistSave) bool {
	if !p.saving || result.generation != p.generation {
		return false
	}
	p.saving = false
	if result.Err == nil {
		p.Lists, p.Unavailable = result.lists, result.unavailable
	}
	return true
}

func playlistAvailability(lists []playlist.List) map[string]string {
	unavailable := map[string]string{}
	checked := map[string]bool{}
	for _, list := range lists {
		for _, track := range list.Tracks {
			path := track.Path
			if checked[path] || audiourl.IsHTTP(path) {
				continue
			}
			checked[path] = true
			if issue := playlistPathIssue(path); issue != "" {
				unavailable[path] = issue
			}
		}
	}
	return unavailable
}
func playlistPathIssue(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return "Missing or unreadable"
	}
	if !info.Mode().IsRegular() {
		return "Not a regular file"
	}
	return ""
}

// Existing availability is immutable until an explicit reload. Only added paths
// absent from the published snapshot need a filesystem check after a save.
func playlistAddedAvailability(previous []playlist.List, added []library.Track, unavailable map[string]string) map[string]string {
	if len(added) == 0 {
		return unavailable
	}
	paths := make(map[string]bool, len(added))
	for _, track := range added {
		if !audiourl.IsHTTP(track.Path) {
			paths[track.Path] = true
		}
	}
	for _, list := range previous {
		for _, track := range list.Tracks {
			delete(paths, track.Path)
		}
	}
	if len(paths) == 0 {
		return unavailable
	}
	result := maps.Clone(unavailable)
	if result == nil {
		result = make(map[string]string)
	}
	for path := range paths {
		if issue := playlistPathIssue(path); issue != "" {
			result[path] = issue
		} else {
			delete(result, path)
		}
	}
	return result
}
