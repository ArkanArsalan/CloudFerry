package main

import (
	"path/filepath"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/filestatus"
)

// newTracker builds the per-file state of one pair (FR-20). sink may be nil.
func newTracker(p config.Pair, local string, pp pairPaths, sink *eventSink, homes *homeMounts) *filestatus.Tracker {
	roots := []string{local}
	if p.Local != local {
		roots = append(roots, p.Local)
	}
	cfg := filestatus.Config{
		Roots:    roots,
		Exclude:  []string{pp.WorkDir, pp.Trash, filepath.Dir(pp.Journal), filepath.Dir(pp.Filters), filepath.Dir(pp.State)},
		Ignore:   p.IgnorePatterns(),
		Units:    func() *filestatus.UnitsView { return unitsView(pp.WorkDir) },
		Mounts:   homes.Get,
		HomeMode: p.HomeMode,
	}
	if sink != nil {
		cfg.Emit = func(paths []string, all bool) {
			if paths == nil {
				paths = []string{}
			}
			sink.hub.Publish(p.Name, "files", api.FilesData{Pair: p.Name, Paths: paths, All: all})
		}
	}
	return filestatus.New(cfg)
}

// unitsView reads the pair's folder switches; nil in whole mode (or if unreadable).
func unitsView(workDir string) *filestatus.UnitsView {
	st, err := units.Store{Dir: workDir}.Load()
	if err != nil || st.Mode != units.ModeUnits {
		return nil
	}
	v := &filestatus.UnitsView{On: map[string]bool{}, Known: map[string]bool{}, RootOn: st.Root.On && st.Root.Linked}
	for _, u := range st.Units {
		v.Known[u.Folder] = true
		if u.On {
			v.On[u.Folder] = true
		}
	}
	return v
}

// FileStatus answers GET /v1/files/status (FR-20).
func (b *daemonBackend) FileStatus(paths []string) []api.FileState {
	var ts []*filestatus.Tracker
	var names []string // of the pair of each tracker
	for _, d := range b.list() {
		if d.ft != nil {
			ts = append(ts, d.ft)
			names = append(names, d.pair.Name)
		}
	}
	states := filestatus.Query(ts, paths)
	out := make([]api.FileState, len(paths))
	for i, p := range paths {
		out[i] = api.FileState{Path: p, State: states[i]}
		for k, t := range ts { // the pair that filestatus.Query answered from
			if _, ok := t.Rel(p); ok {
				out[i].Pair = names[k]
				break
			}
		}
	}
	return out
}

// seedConflicts fills the pair's conflict set from the history (at start).
func (b *daemonBackend) seedConflicts(d *pairDaemon) {
	cs, err := b.Conflicts(d.pair.Name)
	if err != nil || d.ft == nil {
		return // no history: conflicts are learned from the next runs
	}
	for _, c := range cs {
		d.ft.AddConflict(c.Path, c.Copy)
	}
}
