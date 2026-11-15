// Package filestatus answers "what is the state of this file" for one pair
// (FR-20) from in-memory sets: it never walks the disk and never reads the
// journal per query. The sets are fed by journal appends and acks and by the
// results of runs.
package filestatus

import (
	"github.com/ArkanArsalan/CloudFerry/internal/homemap"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// File states, worst last in the order of the precedence in State.
const (
	Synced   = "synced"
	Syncing  = "syncing"
	Pending  = "pending"
	Conflict = "conflict"
	Error    = "error"
	Off      = "off"
	Ignored  = "ignored"
	Outside  = "outside"
)

// Limits of the "files" event.
const (
	MaxEventPaths = 500
	DefaultDelay  = 400 * time.Millisecond // first change to event: well under the 500 ms of FR-20 (a)
)

// UnitsView describes the top-level folders of a pair in units mode.
type UnitsView struct {
	On    map[string]bool // folders that are switched on
	Known map[string]bool // every folder the pair has a unit for
	// RootOn (home mode): the files directly in the home folder are switched on.
	RootOn bool
}

// Config configures one pair's Tracker.
type Config struct {
	Roots   []string // absolute pair folder, as configured and symlink-resolved; Roots[0] is used to build paths
	Exclude []string // absolute CloudFerry directories: a path in them is "outside"
	Ignore  []string // path.Match patterns for one path element (the watcher's rules)
	// Units returns the units view, or nil in whole mode. Called once per batch.
	Units func() *UnitsView
	// Mounts returns the pair's switched-on home folders (D-046), seen as
	// "<name>/..." paths. May be nil. Must be cheap: it is called per path.
	Mounts func() homemap.Mounts
	// Emit receives the absolute paths whose state may have changed, or all=true
	// when there are too many to list. Called outside any lock.
	Emit  func(paths []string, all bool)
	Delay time.Duration // 0: DefaultDelay
	// HomeMode (D-048): Roots[0] is the user's home folder. Only the files of
	// switched-on home folders (Mounts) and the visible files directly in it are
	// inside; everything else, hidden or not, is "outside".
	HomeMode bool
}

// pathSet is a set of relative paths that also knows which folders contain a member.
type pathSet struct {
	self map[string]struct{}
	anc  map[string]int // folder -> number of members below it ("" is the pair root)
}

func newSet() pathSet { return pathSet{self: map[string]struct{}{}, anc: map[string]int{}} }

// parents calls f for every folder above p, ending with the root "".
func parents(p string, f func(string)) {
	for p != "" {
		i := strings.LastIndexByte(p, '/')
		if i < 0 {
			p = ""
		} else {
			p = p[:i]
		}
		f(p)
	}
}

func (s *pathSet) add(p string) {
	if _, ok := s.self[p]; ok {
		return
	}
	s.self[p] = struct{}{}
	parents(p, func(a string) { s.anc[a]++ })
}

func (s *pathSet) del(p string) {
	if _, ok := s.self[p]; !ok {
		return
	}
	delete(s.self, p)
	parents(p, func(a string) {
		if s.anc[a]--; s.anc[a] <= 0 {
			delete(s.anc, a)
		}
	})
}

func (s *pathSet) has(p string) bool {
	_, ok := s.self[p]
	return ok || s.anc[p] > 0
}

// Tracker is the per-file state of one pair.
type Tracker struct {
	cfg Config

	mu       sync.RWMutex
	pending  pathSet
	pseq     map[string]uint64 // pending path -> seq of its newest journal entry
	acked    uint64            // highest acknowledged seq: later notes with a lower seq are stale
	overflow uint64            // seq of an unacknowledged overflow entry: "unknown changes"
	errs     pathSet
	confs    map[string]string // conflict copy -> original
	confSet  pathSet
	syncing  bool

	dirty    map[string]struct{}
	allDirty bool
	timer    *time.Timer
}

// New returns an empty Tracker.
func New(cfg Config) *Tracker {
	if cfg.Delay <= 0 {
		cfg.Delay = DefaultDelay
	}
	return &Tracker{cfg: cfg, pending: newSet(), pseq: map[string]uint64{}, errs: newSet(),
		confs: map[string]string{}, confSet: newSet(), dirty: map[string]struct{}{}}
}

// markLocked records that rel (and the folders above it) may have changed and
// arms the event timer. Callers hold t.mu for writing.
func (t *Tracker) markLocked(rel string) {
	if !t.allDirty {
		t.dirty[rel] = struct{}{}
		parents(rel, func(a string) { t.dirty[a] = struct{}{} })
		if len(t.dirty) > MaxEventPaths {
			t.allDirty, t.dirty = true, map[string]struct{}{}
		}
	}
	t.armLocked()
}

func (t *Tracker) markAllLocked() {
	t.allDirty, t.dirty = true, map[string]struct{}{}
	t.armLocked()
}

func (t *Tracker) armLocked() {
	if t.timer == nil && t.cfg.Emit != nil {
		t.timer = time.AfterFunc(t.cfg.Delay, t.flush)
	}
}

func (t *Tracker) mounts() homemap.Mounts {
	if t.cfg.Mounts == nil {
		return nil
	}
	return t.cfg.Mounts()
}

func (t *Tracker) abs(rel string) string {
	if p, ok := t.mounts().Abs(rel); ok {
		return p
	}
	if rel == "" {
		return t.cfg.Roots[0]
	}
	return filepath.Join(t.cfg.Roots[0], filepath.FromSlash(rel))
}

// flush sends one coalesced "files" notification.
func (t *Tracker) flush() {
	t.mu.Lock()
	t.timer = nil
	all := t.allDirty
	paths := make([]string, 0, len(t.dirty))
	for rel := range t.dirty {
		paths = append(paths, t.abs(rel))
	}
	t.allDirty, t.dirty = false, map[string]struct{}{}
	t.mu.Unlock()
	if all || len(paths) > 0 {
		if all {
			paths = nil
		}
		t.cfg.Emit(paths, all)
	}
}

// Note records a journal entry that was appended with this seq. An empty path
// is an overflow ("unknown changes"). Notes older than the last ack are ignored.
func (t *Tracker) Note(seq uint64, paths ...string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if seq <= t.acked {
		return
	}
	for _, p := range paths {
		if p == "" {
			t.overflow = max(t.overflow, seq)
			t.markAllLocked()
			continue
		}
		if old := t.pseq[p]; seq > old {
			t.pseq[p] = seq
		}
		t.pending.add(p)
		t.markLocked(p)
	}
}

// Refresh tells listeners that the state of every path may have changed (for
// example after a home folder was switched on or off).
func (t *Tracker) Refresh() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.markAllLocked()
}

// Acked clears the pending paths whose newest entry is at or below mark.
func (t *Tracker) Acked(mark uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if mark > t.acked {
		t.acked = mark
	}
	for p, s := range t.pseq {
		if s <= mark {
			delete(t.pseq, p)
			t.pending.del(p)
			t.markLocked(p)
		}
	}
	if t.overflow != 0 && t.overflow <= mark {
		t.overflow = 0
		t.markAllLocked()
	}
}

// SetSyncing tells the Tracker whether the pair is syncing now. Pending paths
// change state when it flips.
func (t *Tracker) SetSyncing(on bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.syncing == on {
		return
	}
	t.syncing = on
	if t.overflow != 0 {
		t.markAllLocked()
		return
	}
	for p := range t.pseq {
		t.markLocked(p)
	}
}

// SetErrors replaces the set of files named in the last run's errors.
func (t *Tracker) SetErrors(rels []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for p := range t.errs.self {
		t.markLocked(p)
	}
	t.errs = newSet()
	for _, p := range rels {
		t.errs.add(p)
		t.markLocked(p)
	}
}

func (t *Tracker) rebuildConfLocked() {
	t.confSet = newSet()
	for cp, orig := range t.confs {
		t.confSet.add(cp)
		t.confSet.add(orig)
		t.markLocked(cp)
		t.markLocked(orig)
	}
}

// AddConflict records a conflict: the original and its copy are both in conflict.
func (t *Tracker) AddConflict(orig, cp string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.confs[cp] = orig
	t.rebuildConfLocked()
}

// SetConflicts replaces all conflicts (copy -> original); used at start.
func (t *Tracker) SetConflicts(m map[string]string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.confs = map[string]string{}
	for cp, orig := range m {
		t.confs[cp] = orig
	}
	t.rebuildConfLocked()
}

// RemoveConflict forgets a resolved conflict copy.
func (t *Tracker) RemoveConflict(cp string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	orig, ok := t.confs[cp]
	if !ok {
		return
	}
	delete(t.confs, cp)
	t.markLocked(cp)
	t.markLocked(orig)
	t.rebuildConfLocked()
}

// Rel turns an absolute path into a path relative to the pair folder. ok is
// false for a path outside the pair or in CloudFerry's own directories.
func (t *Tracker) Rel(abs string) (rel string, ok bool) {
	abs = filepath.Clean(abs)
	for _, ex := range t.cfg.Exclude {
		if within(ex, abs) {
			return "", false
		}
	}
	m := t.mounts()
	if rel, ok := m.Rel(abs); ok {
		return rel, true
	}
	for _, r := range t.cfg.Roots {
		if within(r, abs) {
			rel, _ = filepath.Rel(r, abs)
			if rel == "." {
				return "", !t.cfg.HomeMode
			}
			rel = filepath.ToSlash(rel)
			if t.cfg.HomeMode && !t.homeTopFile(rel) {
				return "", false
			}
			if m.Has(homemap.Top(rel)) {
				return "", false // that name is the home folder, not a folder of the pair's local folder
			}
			return rel, true
		}
	}
	return "", false
}

// homeTopFile reports whether rel is a visible entry directly in the home
// folder that is not a folder (home mode): the only part of it that is inside
// besides the switched-on home folders.
func (t *Tracker) homeTopFile(rel string) bool {
	if rel == "" || strings.Contains(rel, "/") || strings.HasPrefix(rel, ".") {
		return false
	}
	fi, err := os.Lstat(t.abs(rel))
	return err != nil || !fi.IsDir()
}

func within(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (t *Tracker) ignored(rel string) bool {
	for _, el := range strings.Split(rel, "/") {
		for _, p := range t.cfg.Ignore {
			if ok, _ := path.Match(p, el); ok {
				return true
			}
		}
	}
	return false
}

// States answers a batch of relative paths, in order.
func (t *Tracker) States(rels []string) []string {
	var uv *UnitsView
	if t.cfg.Units != nil {
		uv = t.cfg.Units()
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]string, len(rels))
	for i, rel := range rels {
		out[i] = t.stateLocked(rel, uv)
	}
	return out
}

// off reports whether rel is inside a switched-off top-level folder (units mode).
func (t *Tracker) off(rel string, uv *UnitsView) bool {
	if uv == nil || rel == "" {
		return false
	}
	top, _, nested := strings.Cut(rel, "/")
	if t.cfg.HomeMode { // Rel has left only switched-on folders and top-level files
		return !uv.On[top] && !nested && !uv.RootOn
	}
	switch {
	case uv.On[top]:
		return false
	case nested, uv.Known[top]:
		return true // a folder that is off, or a new folder
	}
	// A single name that is not a known folder: a file of the root unit, or a new folder.
	fi, err := os.Lstat(t.abs(top))
	return err == nil && fi.IsDir()
}

func (t *Tracker) stateLocked(rel string, uv *UnitsView) string {
	switch {
	case t.ignored(rel):
		return Ignored
	case t.off(rel, uv):
		return Off
	case t.errs.has(rel):
		return Error
	case t.confSet.has(rel):
		return Conflict
	case t.pending.has(rel) || t.overflow != 0:
		if t.syncing {
			return Syncing
		}
		return Pending
	}
	return Synced
}

// Query answers a batch of absolute paths across pairs, in order.
func Query(ts []*Tracker, paths []string) []string {
	out := make([]string, len(paths))
	type batch struct {
		idx  []int
		rels []string
	}
	groups := make([]batch, len(ts))
	for i, p := range paths {
		out[i] = Outside
		for k, t := range ts {
			if rel, ok := t.Rel(p); ok {
				groups[k].idx = append(groups[k].idx, i)
				groups[k].rels = append(groups[k].rels, rel)
				break
			}
		}
	}
	for k, g := range groups {
		if len(g.idx) == 0 {
			continue
		}
		for n, st := range ts[k].States(g.rels) {
			out[g.idx[n]] = st
		}
	}
	return out
}
