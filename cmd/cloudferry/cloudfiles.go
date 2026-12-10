package main

// Shared checks of the Cloud tab actions (FR-45): which pair, which entries,
// which names are free. Nothing the app sends is trusted.

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
)

// cloudAccess is the pair of a Cloud tab call; it fails if the pair cannot reach its cloud.
func (b *daemonBackend) cloudAccess(name string) (cloudScope, error) {
	d, err := b.lookup(name)
	if err != nil {
		return cloudScope{}, err
	}
	if d.isSignedOut() {
		return cloudScope{}, signedOutErr(name)
	}
	if b.onb == nil {
		return cloudScope{}, fmt.Errorf("%w: this daemon cannot reach the cloud", api.ErrUnavailable)
	}
	s := cloudScope{d: d, p: d.pairSnap()}
	err = s.load()
	for _, o := range b.list() {
		x := cloudScope{d: o, p: o.pairSnap()}
		if err != nil || o == d || !sameDrive(s, x) {
			continue
		}
		err = x.load()
		s.others = append(s.others, x)
	}
	if err != nil {
		return cloudScope{}, fmt.Errorf("%w: cannot read which folders are switched on, so nothing was done: %v", api.ErrUnavailable, err)
	}
	return s, nil
}

// holdSyncs runs f while no sync runs of any pair whose synced area a change at
// paths can reach (I5). The pairs are held in the order of the daemon's list, so
// two calls cannot wait for each other. f does not run if it returns an error.
func (b *daemonBackend) holdSyncs(ctx context.Context, s cloudScope, paths []string, f func()) error {
	var held []*pairDaemon
	for _, d := range b.list() {
		if d.s != nil && slices.ContainsFunc(s.all(), func(x cloudScope) bool {
			return x.d == d && slices.ContainsFunc(paths, x.touches)
		}) {
			held = append(held, d)
		}
	}
	var hold func(int) error
	hold = func(i int) error {
		if i == len(held) {
			f()
			return nil
		}
		var inner error
		err := held[i].s.RunIdle(ctx, func() error { inner = hold(i + 1); return nil })
		return errors.Join(err, inner)
	}
	if err := hold(0); err != nil {
		return err
	}
	for _, d := range held {
		d.dirs.bump()
		d.homesChanged()
	}
	return nil
}

// checkTargets validates the cloud paths that new entries names ("" = skipped)
// in dir would get.
func checkTargets(dir string, names []string) error {
	for _, n := range names {
		if n == "" {
			continue
		}
		if len(n) > nameMax {
			return badRequest("the name %q is too long", n)
		}
		if err := api.CheckCloudPath(joinCloud(dir, n)); err != nil {
			return err
		}
	}
	return nil
}

// nameMax is the most bytes a file name can have on Linux and in the clouds.
const nameMax = 255

// cutName shortens s to at most n bytes without splitting a character.
func cutName(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

// cloudSource is an existing cloud file or folder.
type cloudSource struct {
	rel, name string
	isDir     bool
	size      int64
	modTime   time.Time
}

// checkPaths checks a selection: real paths below the root, none inside another.
func checkPaths(paths []string) ([]string, error) {
	if len(paths) == 0 || len(paths) > api.CloudPathsMax {
		return nil, badRequest("name between 1 and %d files or folders", api.CloudPathsMax)
	}
	seen := map[string]bool{}
	var out []string
	for _, p := range paths {
		if p == "" {
			return nil, badRequest("the top of the drive cannot be selected")
		}
		if err := api.CheckCloudPath(p); err != nil {
			return nil, err
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, p := range out {
		for up := path.Dir(p); up != "."; up = path.Dir(up) {
			if seen[up] {
				return nil, badRequest("%q is already part of the selected folder %q", p, up)
			}
		}
	}
	return out, nil
}

func (b *daemonBackend) cloudEntries(ctx context.Context, s cloudScope, dir string) ([]rclonecmd.Entry, error) {
	ents, err := b.onb.a.runner.ListEntries(ctx, s.p.Remote+":"+dir)
	if errors.Is(err, rclonecmd.ErrNotFound) {
		return nil, fmt.Errorf("%w: the %s folder %q does not exist", api.ErrNotFound, cloudName(s.p.Provider), dir)
	}
	return ents, err
}

// cloudSources looks up every path in a fresh listing of its folder.
func (b *daemonBackend) cloudSources(ctx context.Context, s cloudScope, paths []string) ([]cloudSource, error) {
	paths, err := checkPaths(paths)
	if err != nil {
		return nil, err
	}
	listed := map[string]map[string]rclonecmd.Entry{}
	var out []cloudSource
	for _, rel := range paths {
		dir, name := splitCloud(rel)
		if listed[dir] == nil {
			ents, err := b.cloudEntries(ctx, s, dir)
			if err != nil {
				return nil, err
			}
			m := map[string]rclonecmd.Entry{}
			for _, e := range ents {
				m[e.Name] = e
			}
			listed[dir] = m
		}
		e, ok := listed[dir][name]
		if !ok {
			return nil, fmt.Errorf("%w: %q does not exist in %s any more", api.ErrNotFound, rel, cloudName(s.p.Provider))
		}
		out = append(out, cloudSource{rel: rel, name: name, isDir: e.IsDir, size: max(e.Size, 0), modTime: e.ModTime})
	}
	return out, nil
}

// treeSize counts the files and bytes of a source, markers aside.
func (b *daemonBackend) treeSize(ctx context.Context, s cloudScope, src cloudSource) (files int, size int64, err error) {
	if !src.isDir {
		return 1, src.size, nil
	}
	ents, err := b.onb.a.runner.ListTree(ctx, s.p.Remote+":"+src.rel)
	if err != nil {
		return 0, 0, err
	}
	for _, e := range ents {
		if !e.IsDir && !strings.HasPrefix(path.Base(e.Name), ".cloudferry-") {
			files, size = files+1, size+max(e.Size, 0)
		}
	}
	return files, size, nil
}

func checkConflict(c string) error {
	if c != api.ConflictFail && c != api.ConflictKeepBoth && c != api.ConflictSkip {
		return badRequest(`conflict must be "", "keep_both" or "skip"`)
	}
	return nil
}

// freeName picks the name for a new entry in a folder with the taken (folded)
// names, so that nothing is ever overwritten; "" means skip it.
func freeName(taken map[string]bool, name string, isDir bool, conflict string) (string, error) {
	if !taken[foldName(name)] {
		taken[foldName(name)] = true
		return name, nil
	}
	switch conflict {
	case api.ConflictSkip:
		return "", nil
	case api.ConflictKeepBoth:
		ext := ""
		if e := path.Ext(name); !isDir && e != name {
			ext = e
		}
		stem := strings.TrimSuffix(name, ext)
		for n := 1; ; n++ {
			c := stem + " (" + strconv.Itoa(n) + ")" + ext
			if !taken[foldName(c)] {
				taken[foldName(c)] = true
				return c, nil
			}
		}
	}
	return "", fmt.Errorf("%w: %q already exists there", api.ErrExists, name)
}

// freeNames picks a target name for every source (see freeName).
func freeNames(taken map[string]bool, srcs []cloudSource, conflict string) ([]string, error) {
	names := make([]string, len(srcs))
	for i, s := range srcs {
		n, err := freeName(taken, s.name, s.isDir, conflict)
		if err != nil {
			return nil, err
		}
		names[i] = n
	}
	return names, nil
}
