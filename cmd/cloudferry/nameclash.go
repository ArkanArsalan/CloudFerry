package main

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/ArkanArsalan/CloudFerry/internal/homemap"
	"github.com/ArkanArsalan/CloudFerry/internal/watcher"
)

// Apple clients write names decomposed (NFD), Linux tools usually composed
// (NFC). rclone bisync treats both spellings as one name, so when both exist
// side by side only one of them syncs and the sides never converge. Files are
// never renamed for the user: the clash is only detected and reported.

// findNameClashes returns, for the directory dir, every group of entries whose
// names are equal after NFC but differ in bytes. Each group is sorted.
func findNameClashes(dir string) [][]string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	return clashGroups(ents)
}

func clashGroups(ents []os.DirEntry) [][]string {
	by := map[string][]string{}
	for _, e := range ents {
		k := norm.NFC.String(e.Name())
		by[k] = append(by[k], e.Name())
	}
	var out [][]string
	for _, g := range by {
		if len(g) > 1 {
			sort.Strings(g)
			out = append(out, g)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	return out
}

func nonASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return true
		}
	}
	return false
}

// nameClashes watches one pair's change events for NFC/NFD name clashes. It
// looks at the folder of a changed file only when the name is not plain ASCII
// (or the folder already has a clash, to notice it was resolved), so a sync
// of ordinary names costs nothing.
type nameClashes struct {
	root   string
	mounts func() homemap.Mounts  // switched-on home folders (D-046); may be nil
	warn   func(dir, name string) // a new clash was found; dir is relative, "." for the root
	onSet  func(paths []string)   // the set of clashing paths (relative) changed
	mu     sync.Mutex
	byDir  map[string][]string // relative dir -> clashing relative paths
	warned map[string]bool     // dir|nfc name already reported
}

func newNameClashes(root string, warn func(dir, name string), onSet func([]string)) *nameClashes {
	return &nameClashes{root: root, warn: warn, onSet: onSet, byDir: map[string][]string{}, warned: map[string]bool{}}
}

// Paths returns the relative paths that currently clash, sorted.
func (n *nameClashes) Paths() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []string
	for _, ps := range n.byDir {
		out = append(out, ps...)
	}
	sort.Strings(out)
	return out
}

// Check looks at the folder of the changed relative path rel.
func (n *nameClashes) Check(rel string) {
	dir := path.Dir(rel)
	n.mu.Lock()
	_, had := n.byDir[dir]
	n.mu.Unlock()
	if !had && !nonASCII(path.Base(rel)) {
		return
	}
	n.apply(dir, findNameClashes(n.dirPath(dir)))
}

// dirPath is the absolute path of the pair-relative folder dir: inside a home
// folder if dir starts with one, else inside the pair's local folder.
func (n *nameClashes) dirPath(dir string) string {
	if n.mounts != nil {
		if p, ok := n.mounts().Abs(dir); ok {
			return p
		}
	}
	return filepath.Join(n.root, filepath.FromSlash(dir))
}

// apply records the clash groups found in the relative folder dir and reports
// the new ones.
func (n *nameClashes) apply(dir string, groups [][]string) {
	var paths []string
	var fresh []string
	n.mu.Lock()
	for _, g := range groups {
		for _, name := range g {
			paths = append(paths, path.Join(dir, name))
		}
		k := dir + "|" + norm.NFC.String(g[0])
		if !n.warned[k] {
			n.warned[k] = true
			fresh = append(fresh, g[0])
		}
	}
	changed := len(paths) != len(n.byDir[dir])
	if len(paths) == 0 {
		delete(n.byDir, dir)
	} else {
		n.byDir[dir] = paths
	}
	n.mu.Unlock()
	for _, name := range fresh {
		n.warn(dir, name)
	}
	if changed && n.onSet != nil {
		n.onSet(n.Paths())
	}
}

// Limits of the start-up scan: it is a courtesy for clashes that exist before
// the daemon starts, never a reason to hold anything up.
const (
	scanMaxDirs = 20000
	scanMaxTime = 30 * time.Second
)

// Scan walks the pair folder once, breadth first, and checks every folder for
// clashes, stopping after maxDirs folders, maxTime or ctx. It follows the
// watcher's rules: ignored names are skipped, symlinks are not followed and
// folders on another file system are not entered. Call it in the background.
func (n *nameClashes) Scan(ctx context.Context, ignore []string, maxDirs int, maxTime time.Duration) {
	n.scanTree(ctx, n.root, ".", ignore, maxDirs, maxTime)
}

// ScanHome is Scan for the home folder `name` at base (D-046); its folders are
// reported as "<name>/...".
func (n *nameClashes) ScanHome(ctx context.Context, name, base string, ignore []string, maxDirs int, maxTime time.Duration) {
	n.scanTree(ctx, base, name, ignore, maxDirs, maxTime)
}

// scanTree scans the tree at base, whose pair-relative path is prefix.
func (n *nameClashes) scanTree(ctx context.Context, base, prefix string, ignore []string, maxDirs int, maxTime time.Duration) {
	rootFi, err := os.Lstat(base)
	if err != nil {
		return
	}
	var skip homemap.Mounts // in the pair folder, names that are home folders instead
	if prefix == "." && n.mounts != nil {
		skip = n.mounts()
	}
	deadline := time.Now().Add(maxTime)
	queue := []string{"."}
	for seen := 0; len(queue) > 0 && seen < maxDirs && ctx.Err() == nil && time.Now().Before(deadline); seen++ {
		dir := queue[0]
		queue = queue[1:]
		ents, err := os.ReadDir(filepath.Join(base, filepath.FromSlash(dir)))
		if err != nil {
			continue
		}
		n.apply(path.Join(prefix, dir), clashGroups(ents))
		for _, e := range ents {
			child := path.Join(dir, e.Name())
			if e.Type()&fs.ModeSymlink != 0 || !e.IsDir() || watcher.Ignored(ignore, child) || (dir == "." && skip != nil && skip.Has(e.Name())) {
				continue
			}
			if fi, err := e.Info(); err == nil && !watcher.SameDevice(base, rootFi, filepath.Join(base, filepath.FromSlash(child)), fi) {
				continue
			}
			queue = append(queue, child)
		}
	}
}

// tee forwards the watcher's events to the returned channel, showing each
// created, changed or removed path to n on the way. It ends when src closes.
func (n *nameClashes) tee(src <-chan watcher.Event) <-chan watcher.Event {
	out := make(chan watcher.Event, cap(src))
	go func() {
		defer close(out)
		for ev := range src {
			if ev.Path != "" && ev.Op != watcher.OpOverflow {
				n.Check(ev.Path)
			}
			out <- ev
		}
	}()
	return out
}

// clashMessage is the text shown to the user.
func clashMessage(dir, name string) string {
	where := dir
	if dir == "." {
		where = "the top folder"
	}
	return fmt.Sprintf("Two files in %s have names that look the same (%s). rclone can only sync one of them: rename one.", where, name)
}
