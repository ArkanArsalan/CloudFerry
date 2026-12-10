package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
)

// Home mode (D-048): the pair's local side is the user's home folder. The
// folder switches are the home folders of D-046; this file adds the list with
// sizes and suggestions, and the files directly in the home folder.

// suggestedHome are the folders pre-selected in setup (D-048 c).
var suggestedHome = []string{"Desktop", "Documents", "Pictures", "Music", "Videos", "Downloads", "Projects"}

// xdgKeys are the user-dirs.dirs entries whose localized names are suggested too.
var xdgKeys = map[string]bool{"XDG_DESKTOP_DIR": true, "XDG_DOCUMENTS_DIR": true, "XDG_PICTURES_DIR": true,
	"XDG_MUSIC_DIR": true, "XDG_VIDEOS_DIR": true, "XDG_DOWNLOAD_DIR": true}

// suggestedNames returns the suggested folder names: the fixed ones plus the
// localized names of the XDG folders that lie directly in home.
func suggestedNames(home string) map[string]bool {
	out := map[string]bool{}
	for _, n := range suggestedHome {
		out[n] = true
	}
	f, err := os.Open(filepath.Join(home, ".config", "user-dirs.dirs"))
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok || !xdgKeys[k] {
			continue
		}
		v = strings.Trim(v, `"`)
		rest, ok := strings.CutPrefix(v, "$HOME/")
		if !ok {
			rest, ok = strings.CutPrefix(v, home+"/")
		}
		rest = strings.TrimRight(rest, "/")
		if ok && rest != "" && !strings.ContainsRune(rest, '/') && !strings.HasPrefix(rest, ".") {
			out[rest] = true
		}
	}
	return out
}

// sizeCache computes folder sizes in the background (never in a request), with
// a time limit per folder, and keeps them. Get returns -1 until a size is known.
type sizeCache struct {
	mu    sync.Mutex
	m     map[string]*sizeEntry
	sem   chan struct{}
	limit time.Duration // per folder; a folder that takes longer is reported with what was counted
	ttl   time.Duration // a size older than this is counted again (the old value is shown meanwhile)
	// measure, if set, counts a key instead of walking it as a local folder
	// (the cloud sizes); it returns the size, 0 if unknown.
	measure func(key string) int64
	// mounts returns the mount point lookup for one count; nil means mountLookup.
	mounts func() func(string) bool
}

type sizeEntry struct {
	size int64
	done bool
	busy bool
	at   time.Time
}

func newSizeCache() *sizeCache {
	return &sizeCache{m: map[string]*sizeEntry{}, sem: make(chan struct{}, 2), limit: 10 * time.Second, ttl: 5 * time.Minute}
}

// Get returns the cached size of dir, or -1 while it is being counted.
func (c *sizeCache) Get(dir string) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.m[dir]
	if e == nil {
		e = &sizeEntry{size: -1}
		c.m[dir] = e
	}
	if !e.busy && (!e.done || time.Since(e.at) > c.ttl) {
		e.busy = true
		go c.count(dir, e)
	}
	if !e.done {
		return -1
	}
	return e.size
}

// Forget drops the cached size of dir (it changed).
func (c *sizeCache) Forget(dir string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.m[dir]; e != nil && !e.busy {
		delete(c.m, dir)
	}
}

func (c *sizeCache) count(dir string, e *sizeEntry) {
	c.sem <- struct{}{}
	defer func() { <-c.sem }()
	deadline := time.Now().Add(c.limit)
	var total int64
	if c.measure != nil {
		total = c.measure(dir)
		c.mu.Lock()
		e.size, e.done, e.busy, e.at = total, true, false, time.Now()
		c.mu.Unlock()
		return
	}
	lookup := mountLookup
	if c.mounts != nil {
		lookup = c.mounts
	}
	isMount := lookup()
	if isMount(dir) { // a mounted drive is never sized: no request goes into it
		c.mu.Lock()
		e.size, e.done, e.busy, e.at = 0, true, false, time.Now()
		c.mu.Unlock()
		return
	}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if time.Now().After(deadline) {
			return fs.SkipAll
		}
		if err == nil && d.IsDir() && p != dir && isMount(p) {
			return fs.SkipDir // a nested mount is not walked
		}
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				total += fi.Size()
			}
		}
		return nil
	})
	c.mu.Lock()
	e.size, e.done, e.busy, e.at = total, true, false, time.Now()
	c.mu.Unlock()
}

// sizeOf is the cached size of dir (see sizeCache.Get).
func (b *daemonBackend) sizeOf(dir string) int64 {
	if isMountPoint(dir) { // never sized: the app shows no size for a mounted drive
		return 0
	}
	b.mu.Lock()
	if b.sizes == nil {
		b.sizes = newSizeCache()
	}
	c := b.sizes
	b.mu.Unlock()
	return c.Get(dir)
}

// cloudSizeOf is the cached size of a cloud folder ("remote:path/folder"),
// counted in the background by rclone; -1 while it is being counted. A size
// that cannot be counted is 0, so a quick check is not offered for it.
func (b *daemonBackend) cloudSizeOf(dest string) int64 {
	b.mu.Lock()
	if b.cloudSizes == nil {
		c := newSizeCache()
		c.ttl = time.Hour
		c.measure = func(d string) int64 {
			ctx, cancel := context.WithTimeout(b.onb.ctx, 10*time.Minute)
			defer cancel()
			n, err := b.onb.a.runner.DirSize(ctx, d)
			if err != nil {
				return 0
			}
			return n
		}
		b.cloudSizes = c
	}
	c := b.cloudSizes
	b.mu.Unlock()
	return c.Get(dest)
}

// cloudDirsTTL is how long the cloud top-level listing of a home mode pair is
// reused: the app polls the list every few seconds while sizes are counted.
const cloudDirsTTL = 30 * time.Second

// dirsCache keeps the last cloud listing. It is dropped when a folder is
// switched on or off (bump) and after any sync (the syncer's last attempt
// changed), so it never shows a stale cloud for long.
type dirsCache struct {
	mu      sync.Mutex
	gen     int
	at      time.Time
	dest    string
	attempt time.Time
	gotGen  int
	names   []string
}

func (c *dirsCache) bump() {
	c.mu.Lock()
	c.gen++
	c.mu.Unlock()
}

// cachedLister is a units.DirLister that reuses the listing of d for cloudDirsTTL.
type cachedLister struct {
	c       *dirsCache
	attempt func() time.Time // the syncer's last attempt: a newer one drops the cache
	inner   units.DirLister
	listed  func() // optional: the cloud was really listed
}

func (l cachedLister) ListDirs(ctx context.Context, dest string) ([]string, error) {
	c, attempt := l.c, l.attempt()
	c.mu.Lock()
	if c.names != nil && c.dest == dest && c.gotGen == c.gen && c.attempt.Equal(attempt) && time.Since(c.at) < cloudDirsTTL {
		out := append([]string(nil), c.names...)
		c.mu.Unlock()
		return out, nil
	}
	gen := c.gen
	c.mu.Unlock()
	names, err := l.inner.ListDirs(ctx, dest)
	if err != nil {
		return nil, err
	}
	if l.listed != nil {
		l.listed()
	}
	c.mu.Lock()
	c.names, c.dest, c.attempt, c.gotGen, c.at = append([]string{}, names...), dest, attempt, gen, time.Now()
	c.mu.Unlock()
	return names, nil
}

// homeModeList answers GET home-folders for a pair in home mode.
func (b *daemonBackend) homeModeList(ctx context.Context, d *pairDaemon, pr engine.LinkRequest, m *units.Manager) (api.HomeFolderList, error) {
	mc := *m
	mc.Lister = cachedLister{c: &d.dirs, attempt: func() time.Time { return d.s.Status().LastAttempt }, inner: m.Lister, listed: func() { b.signInWorks(d) }}
	hl, err := mc.ListHomeMode(ctx, pr)
	if err != nil {
		return api.HomeFolderList{}, foldersErr(err)
	}
	home := b.onb.a.env.Dirs.Home
	sug := suggestedNames(home)
	out := api.HomeFolderList{Mode: units.ModeUnits, HomeMode: true, Folders: []api.HomeFolderInfo{}}
	for _, f := range hl.Folders {
		fi := api.HomeFolderInfo{Name: f.Name, State: f.State, Reason: f.Reason, Note: f.Note, Outcome: f.Outcome, Where: f.Where, Suggested: sug[f.Name]}
		if f.Where == "cloud" {
			fi.SizeBytes = 0 // nothing on this computer yet
		} else {
			fi.SizeBytes = b.sizeOf(filepath.Join(home, f.Name))
		}
		fi.QuickOffered = f.Where == "both" && b.bigEnough(home, f.Name, dest(d.pairSnap()))
		out.Folders = append(out.Folders, fi)
	}
	state := "off"
	if hl.Root.On {
		state = "on"
	}
	out.RootFiles = &api.HomeRootFiles{State: state, Count: hl.Root.Count, SizeBytes: hl.Root.Size, Outcome: hl.Root.Outcome}
	return out, nil
}

// homeFilesTarget is foldersTarget for the files directly in the home folder.
func (b *daemonBackend) homeFilesTarget(name string) (*pairDaemon, engine.LinkRequest, *units.Manager, error) {
	d, pr, m, _, err := b.foldersTarget(name)
	if err != nil {
		return nil, pr, nil, err
	}
	if !d.pair.HomeMode {
		return nil, pr, nil, conflictErr("pair %q is not a home mode pair", name)
	}
	return d, pr, m, nil
}

// HomeFilesPreview shows what syncing the files directly in the home folder
// with the files directly in the cloud folder would do (read-only apart from
// the marker files; never looks at a folder or a hidden file).
func (b *daemonBackend) HomeFilesPreview(ctx context.Context, name string) (_ api.LinkPreview, err error) {
	defer b.signInResult(name, &err)
	d, pr, m, err := b.homeFilesTarget(name)
	if err != nil {
		return api.LinkPreview{}, err
	}
	if err := d.busyErr(""); err != nil {
		return api.LinkPreview{}, err
	}
	var pv engine.Preview
	err = b.idle(ctx, d, func(c context.Context) (err error) {
		pv, err = m.RootPreview(c, pr)
		return err
	})
	if err != nil {
		if errors.Is(err, api.ErrConflict) || errors.Is(err, api.ErrUnavailable) {
			return api.LinkPreview{}, err
		}
		return api.LinkPreview{}, fmt.Errorf("could not preview the files in your home folder: %w. Nothing was uploaded, downloaded, renamed or deleted", err)
	}
	d.links.rememberToken("", pv.Token)
	return apiPreview(d.pairSnap(), pr.Local, pv), nil
}

// HomeFilesApply queues the first link of the files directly in the home
// folder with the token of the preview (I1) and returns at once.
func (b *daemonBackend) HomeFilesApply(ctx context.Context, name, token string) (api.Pair, error) {
	d, pr, m, err := b.homeFilesTarget(name)
	if err != nil {
		return api.Pair{}, err
	}
	if err := b.enqueueLink(d, pr, m, "", token); err != nil {
		return api.Pair{}, err
	}
	return b.pair(d), nil
}

// HomeFilesOff stops syncing the files directly in the home folder. Nothing is deleted.
func (b *daemonBackend) HomeFilesOff(ctx context.Context, name string) (api.FolderOffResult, error) {
	d, pr, m, err := b.homeFilesTarget(name)
	if err != nil {
		return api.FolderOffResult{}, err
	}
	if err := d.busyErr(""); err != nil {
		return api.FolderOffResult{}, err
	}
	var res units.OffResult
	unblocked := false
	err = b.idle(ctx, d, func(context.Context) (err error) {
		res, err = m.RootOff(pr)
		if err == nil && res.GuardCleared {
			unblocked = d.s.Unblock()
		}
		return err
	})
	if err != nil {
		return api.FolderOffResult{}, err
	}
	return api.FolderOffResult{Unblocked: unblocked, Warning: res.Warning}, nil
}
