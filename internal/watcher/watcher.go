package watcher

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Op is the kind of change an Event reports.
type Op string

// Event operations.
const (
	OpCreate Op = "create"
	OpWrite  Op = "write"
	OpRemove Op = "remove"
	// OpOverflow means events were lost or could not be observed: "unknown
	// changes". Path is empty.
	OpOverflow Op = "overflow"
)

// Event is one observed change.
type Event struct {
	Op    Op
	Path  string // relative to the root, slash-separated
	IsDir bool   // best effort; false for a removed path whose type is unknown
	Time  time.Time
}

const eventBuffer = 1024

// Watcher watches a directory tree recursively.
type Watcher struct {
	root    string
	ignore  []string
	rootDev uint64
	// SkipMount, if set, reports whether an absolute path is a mount point
	// (from the mount table; no system call). Such a directory is recorded as
	// skipped and never stat'ed, read or watched. Set it before Run.
	SkipMount func(abs string) bool
	shallow   bool // watch only the root directory, never a folder inside it (D-048)
	events    chan Event

	fsw  *fsnotify.Watcher
	dirs map[string]bool // relative paths of watched directories (Run goroutine only)

	mu      sync.Mutex
	skipped []string
	unread  []string
	lastErr string
	started bool
}

// New prepares a watcher for root, which must be an existing directory.
// Ignore patterns are path.Match patterns for one path element.
func New(root string, ignore []string) (*Watcher, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("watcher: %s is not a directory", abs)
	}
	for _, p := range ignore {
		if _, err := path.Match(p, ""); err != nil {
			return nil, fmt.Errorf("watcher: bad ignore pattern %q: %w", p, err)
		}
	}
	dev, _ := deviceOf(abs, fi)
	return &Watcher{
		root:    abs,
		ignore:  append([]string(nil), ignore...),
		rootDev: dev,
		events:  make(chan Event, eventBuffer),
		dirs:    make(map[string]bool),
	}, nil
}

// NewShallow is New for a folder whose subfolders must not be read or watched
// (the home folder of a home mode pair, D-048): only the entries directly in
// root are watched. A new folder directly in root is reported as created; its
// contents are not.
func NewShallow(root string, ignore []string) (*Watcher, error) {
	w, err := New(root, ignore)
	if w != nil {
		w.shallow = true
	}
	return w, err
}

// Events returns the event channel; it is closed when Run returns.
func (w *Watcher) Events() <-chan Event { return w.events }

// Skipped lists directories (relative, slash-separated) that were neither
// watched nor scanned because they are on a different device than the root.
func (w *Watcher) Skipped() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.skipped...)
}

// Unreadable lists directories (relative, slash-separated) that could not be
// watched or read during the initial walk and were skipped.
func (w *Watcher) Unreadable() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.unread...)
}

// LastError is the text of the most recent watch or fsnotify error, or "".
func (w *Watcher) LastError() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.lastErr
}

func (w *Watcher) setErr(err error) {
	w.mu.Lock()
	w.lastErr = err.Error()
	w.mu.Unlock()
}

// ignored reports whether any element of rel matches any ignore pattern.
func (w *Watcher) ignored(rel string) bool { return Ignored(w.ignore, rel) }

// Ignored is the watcher's ignore rule for other walkers of the same folder:
// rel (slash-separated) is ignored if any element matches any pattern.
func Ignored(patterns []string, rel string) bool {
	for _, el := range strings.Split(rel, "/") {
		for _, p := range patterns {
			if ok, _ := path.Match(p, el); ok {
				return true
			}
		}
	}
	return false
}

func (w *Watcher) abs(rel string) string {
	if rel == "" {
		return w.root
	}
	return filepath.Join(w.root, filepath.FromSlash(rel))
}

func (w *Watcher) emit(ctx context.Context, op Op, rel string, isDir bool) bool {
	ev := Event{Op: op, Path: rel, IsDir: isDir, Time: time.Now()}
	select {
	case w.events <- ev:
		return true
	case <-ctx.Done():
		return false
	}
}

// Run watches until ctx is done (returns nil) or a fatal error occurs. It
// may be called once.
func (w *Watcher) Run(ctx context.Context) error {
	w.mu.Lock()
	if w.started {
		w.mu.Unlock()
		return errors.New("watcher: Run called twice")
	}
	w.started = true
	w.mu.Unlock()
	defer close(w.events)

	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer fsw.Close()
	w.fsw = fsw

	if err := w.scan(ctx, "", true); err != nil {
		return err
	}
	return w.loop(ctx, fsw.Events, fsw.Errors)
}

// loop pumps fsnotify events until ctx is done or a fatal condition occurs.
func (w *Watcher) loop(ctx context.Context, evs <-chan fsnotify.Event, errs <-chan error) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-evs:
			if !ok {
				w.emit(ctx, OpOverflow, "", false)
				return errors.New("watcher: fsnotify event channel closed")
			}
			if err := w.handleEvent(ctx, ev); err != nil {
				return err
			}
		case err, ok := <-errs:
			if !ok {
				w.emit(ctx, OpOverflow, "", false)
				return errors.New("watcher: fsnotify error channel closed")
			}
			w.handleError(ctx, err)
		}
	}
}

// handleError reports any fsnotify error, including queue overflow, as
// "unknown changes". Nothing is dropped silently.
func (w *Watcher) handleError(ctx context.Context, err error) {
	w.setErr(err)
	w.emit(ctx, OpOverflow, "", false)
}

func (w *Watcher) handleEvent(ctx context.Context, ev fsnotify.Event) error {
	rel, err := filepath.Rel(w.root, ev.Name)
	if err != nil {
		w.emit(ctx, OpOverflow, "", false)
		return nil
	}
	rel = filepath.ToSlash(rel)
	if rel == "." {
		if ev.Has(fsnotify.Remove) || ev.Has(fsnotify.Rename) {
			w.emit(ctx, OpOverflow, "", false)
			return fmt.Errorf("watcher: root %s was removed or renamed", w.root)
		}
		return nil
	}
	if w.ignored(rel) {
		return nil
	}
	switch {
	case ev.Has(fsnotify.Remove) || ev.Has(fsnotify.Rename):
		wasDir := w.dropTree(rel)
		if !w.emit(ctx, OpRemove, rel, wasDir) {
			return nil
		}
		// A directory may have been recreated (rename-over, quick rm+mkdir)
		// without a Create event we could act on: pick it up now.
		if fi, err := os.Lstat(ev.Name); err == nil && fi.IsDir() && !w.dirs[rel] && w.sameDevice(ev.Name, fi) && !w.shallow {
			if !w.emit(ctx, OpCreate, rel, true) {
				return nil
			}
			return w.scan(ctx, rel, false)
		}
	case ev.Has(fsnotify.Create):
		if w.SkipMount != nil && w.SkipMount(ev.Name) {
			w.skip(rel)
			return nil
		}
		fi, err := os.Lstat(ev.Name)
		if err != nil { // already gone; the remove event follows or came first
			w.emit(ctx, OpCreate, rel, false)
			return nil
		}
		if !fi.IsDir() {
			w.emit(ctx, OpCreate, rel, false)
			return nil
		}
		if !w.sameDevice(ev.Name, fi) {
			w.skip(rel)
			return nil
		}
		if !w.emit(ctx, OpCreate, rel, true) {
			return nil
		}
		if w.shallow {
			return nil
		}
		return w.scan(ctx, rel, false)
	case ev.Has(fsnotify.Write):
		w.emit(ctx, OpWrite, rel, false)
	}
	return nil
}

// SameDevice reports whether path (described by fi) is on the same file system
// as the folder root (rootFi), the rule the watcher uses to not cross mounts.
// It is true where that cannot be told (see deviceOf).
func SameDevice(root string, rootFi os.FileInfo, path string, fi os.FileInfo) bool {
	r, ok1 := deviceOf(root, rootFi)
	d, ok2 := deviceOf(path, fi)
	return !ok1 || !ok2 || r == d
}

func (w *Watcher) sameDevice(path string, fi os.FileInfo) bool {
	d, ok := deviceOf(path, fi)
	return !ok || d == w.rootDev
}

func (w *Watcher) skip(rel string) {
	w.mu.Lock()
	w.skipped = append(w.skipped, rel)
	w.mu.Unlock()
}

// scan adds a watch for the directory rel and then walks it, adding watches
// for every subdirectory. Unless initial, everything found is reported as
// created: the watch is added before the listing so nothing created in
// between is missed. Failure to add a watch is fatal only during the
// initial walk; afterwards it is reported as overflow.
func (w *Watcher) scan(ctx context.Context, rel string, initial bool) error {
	if ctx.Err() != nil {
		return nil
	}
	if err := w.fsw.Add(w.abs(rel)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // vanished
		}
		return w.scanFailed(ctx, initial, rel, fmt.Errorf("watch %s: %w", w.abs(rel), err))
	}
	w.dirs[rel] = true
	entries, err := os.ReadDir(w.abs(rel))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return w.scanFailed(ctx, initial, rel, fmt.Errorf("read %s: %w", w.abs(rel), err))
	}
	for _, e := range entries {
		child := path.Join(rel, e.Name())
		if w.ignored(child) {
			continue
		}
		if e.Type()&fs.ModeSymlink != 0 || !e.IsDir() {
			if !initial && !w.emit(ctx, OpCreate, child, false) {
				return nil
			}
			continue
		}
		if w.shallow {
			continue // a folder is not entered
		}
		if w.SkipMount != nil && w.SkipMount(w.abs(child)) {
			w.skip(child)
			continue
		}
		if fi, err := e.Info(); err == nil && !w.sameDevice(w.abs(child), fi) {
			w.skip(child)
			continue
		}
		if !initial && !w.emit(ctx, OpCreate, child, true) {
			return nil
		}
		if err := w.scan(ctx, child, initial); err != nil {
			return err
		}
	}
	return nil
}

// scanFailed handles a directory that could not be watched or read. Failure
// on the root during the initial walk is fatal; any other directory is
// recorded, reported as overflow and skipped.
func (w *Watcher) scanFailed(ctx context.Context, initial bool, rel string, err error) error {
	w.setErr(err)
	if initial && rel == "" {
		return err
	}
	if initial {
		w.mu.Lock()
		w.unread = append(w.unread, rel)
		w.mu.Unlock()
	}
	w.emit(ctx, OpOverflow, "", false)
	return nil
}

// dropTree forgets rel and every watched directory below it, removing their
// watches, and reports whether rel was a watched directory.
func (w *Watcher) dropTree(rel string) bool {
	wasDir := w.dirs[rel]
	prefix := rel + "/"
	for d := range w.dirs {
		if d == rel || strings.HasPrefix(d, prefix) {
			_ = w.fsw.Remove(w.abs(d)) // may already be gone with the directory
			delete(w.dirs, d)
		}
	}
	return wasDir
}
