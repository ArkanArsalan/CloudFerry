package main

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"

	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/homemap"
	"github.com/ArkanArsalan/CloudFerry/internal/trash"
	"github.com/ArkanArsalan/CloudFerry/internal/watcher"
)

// Home folders (D-046) are treated as mounted at the pair-relative path
// "<name>/": homeMounts says which are switched on, and homeWatch watches
// them and feeds their changes into the pair's journal as "<name>/...".

// homeMounts is the cached set of a pair's switched-on home folders. It is
// reloaded after every change of the folder switches. A nil *homeMounts has
// no mounts.
type homeMounts struct {
	workDir string
	mu      sync.RWMutex
	m       homemap.Mounts
}

func newHomeMounts(workDir string) *homeMounts {
	h := &homeMounts{workDir: workDir}
	h.Reload()
	return h
}

// Get returns the current mounts; the map is never modified after it is returned.
func (h *homeMounts) Get() homemap.Mounts {
	if h == nil {
		return nil
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.m
}

// Reload re-reads the pair's folder switches. An unreadable state keeps the old set.
func (h *homeMounts) Reload() {
	if h == nil {
		return
	}
	st, err := units.Store{Dir: h.workDir}.Load()
	if err != nil {
		return
	}
	m := homemap.Mounts{}
	if st.Mode == units.ModeUnits {
		for _, u := range st.Units {
			if u.On && u.Home != "" {
				m[u.Folder] = u.Home
			}
		}
	}
	h.mu.Lock()
	h.m = m
	h.mu.Unlock()
}

// homeWatch runs one watcher per switched-on home folder and merges their
// events, prefixed with the folder name, into the pair watcher's stream.
// Watchers follow the folder switches: reconcile starts the missing ones and
// stops those of folders that were switched off.
type homeWatch struct {
	homes  *homeMounts
	ignore []string
	log    *slog.Logger
	pair   string
	scan   func(ctx context.Context, name, dir string) // name-clash scan of a newly watched folder; may be nil
	out    chan watcher.Event

	mu     sync.Mutex
	ctx    context.Context // nil until begin
	closed bool
	run    map[string]hwEntry
	wg     sync.WaitGroup
}

type hwEntry struct {
	dir    string
	cancel context.CancelFunc
}

func newHomeWatch(homes *homeMounts, ignore []string, log *slog.Logger, pair string) *homeWatch {
	return &homeWatch{homes: homes, ignore: ignore, log: log, pair: pair, run: map[string]hwEntry{}}
}

// wrap returns the merged stream. It is closed after src closes and every
// home watcher has stopped.
func (h *homeWatch) wrap(src <-chan watcher.Event) <-chan watcher.Event {
	h.out = make(chan watcher.Event, cap(src))
	go func() {
		for ev := range src {
			h.out <- ev
		}
		h.mu.Lock()
		h.closed = true
		for n, e := range h.run {
			e.cancel()
			delete(h.run, n)
		}
		h.mu.Unlock()
		h.wg.Wait()
		close(h.out)
	}()
	return h.out
}

// begin lets the watchers run until ctx ends and starts those that are due.
func (h *homeWatch) begin(ctx context.Context) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.ctx = ctx
	h.mu.Unlock()
	h.reconcile()
}

// reconcile makes the running watchers match the switched-on home folders.
func (h *homeWatch) reconcile() {
	if h == nil {
		return
	}
	want := h.homes.Get()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ctx == nil || h.closed || h.ctx.Err() != nil {
		return
	}
	for n, e := range h.run {
		if want[n] != e.dir {
			e.cancel()
			delete(h.run, n)
		}
	}
	for n, dir := range want {
		if _, ok := h.run[n]; !ok {
			h.startLocked(n, dir)
		}
	}
}

func (h *homeWatch) startLocked(name, dir string) {
	w, err := watcher.New(dir, h.ignore)
	if err != nil {
		h.log.Warn(fmt.Sprintf("home folder %s cannot be watched (it still syncs on the regular check): %v", name, err), "pair", h.pair)
		return
	}
	w.SkipMount = mountLookup()
	ctx, cancel := context.WithCancel(h.ctx)
	h.run[name] = hwEntry{dir, cancel}
	h.wg.Add(2)
	go func() {
		defer h.wg.Done()
		err := runRecovered(func() error { return w.Run(ctx) }, h.log, h.pair, "home folder watcher")
		if err != nil && ctx.Err() == nil {
			h.log.Warn(fmt.Sprintf("home folder %s is no longer watched (it still syncs on the regular check): %v", name, err), "pair", h.pair)
		}
	}()
	go func() {
		defer h.wg.Done()
		for ev := range w.Events() {
			ev.Path = prefixEventPath(name, ev)
			select {
			case h.out <- ev:
			case <-ctx.Done():
				return
			}
		}
	}()
	if h.scan != nil {
		h.wg.Add(1)
		go func() { defer h.wg.Done(); h.scan(ctx, name, dir) }()
	}
}

// prefixEventPath turns a path inside a home folder into the pair-relative one.
func prefixEventPath(name string, ev watcher.Event) string {
	if ev.Op == watcher.OpOverflow {
		return ""
	}
	if ev.Path == "" {
		return name
	}
	return name + "/" + ev.Path
}

// absOf is the absolute path of the pair-relative path rel: inside a home
// folder if its first element is one, else inside the pair's local folder.
func (d *pairDaemon) absOf(rel string) string {
	if p, ok := d.homes.Get().Abs(rel); ok {
		return p
	}
	return filepath.Join(d.pair.Local, filepath.FromSlash(rel))
}

// homesChanged is called after the folder switches changed.
func (d *pairDaemon) homesChanged() {
	d.homes.Reload()
	d.hw.reconcile()
	if d.ft != nil {
		d.ft.Refresh()
	}
}

// restoreRoot is the folder an item is restored into: the home folder's
// parent (the user's home) for an item that a home folder unit trashed, since
// the item path starts with the folder name; the pair's local folder for any
// other item. The home folder must pass the path checks again.
func restoreRoot(pairTrash, workDir, local string, it trash.Item, homeCheck func(workDir, name string) (string, error)) (string, error) {
	folder, home, ok := units.HomeRun(pairTrash, it.RunID)
	if !ok || homemap.Top(it.Path) != folder {
		return local, nil
	}
	if homeCheck == nil {
		return "", fmt.Errorf("this file belongs to the home folder %s, which cannot be checked here", folder)
	}
	real, err := homeCheck(workDir, folder)
	if err != nil {
		return "", fmt.Errorf("this file belongs to the home folder %s, which is not safe to use now: %v", folder, err)
	}
	if real != home || filepath.Base(real) != folder {
		return "", fmt.Errorf("this file belongs to the home folder %s, which now resolves to %s, not %s", folder, real, home)
	}
	return filepath.Dir(real), nil
}
