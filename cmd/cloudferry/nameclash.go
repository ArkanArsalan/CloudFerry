package main

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"sync"

	"golang.org/x/text/unicode/norm"

	"github.com/bezon/cloudferry/internal/watcher"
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
	groups := findNameClashes(filepath.Join(n.root, filepath.FromSlash(dir)))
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
