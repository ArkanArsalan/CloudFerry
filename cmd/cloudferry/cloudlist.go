package main

// Read-only listing of the whole iCloud Drive of a pair's remote, one folder
// at a time (D-056). It changes nothing, takes no sync lock and downloads
// nothing.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
)

// CloudList lists one level of the remote of pair name. rel is relative to the
// root of the remote and was checked by the API (api.CheckCloudPath).
func (b *daemonBackend) CloudList(ctx context.Context, name, rel string) (_ api.CloudListing, err error) {
	defer b.signInResult(name, &err)
	if err := api.CheckCloudPath(rel); err != nil {
		return api.CloudListing{}, err
	}
	d, err := b.lookup(name)
	if err != nil {
		return api.CloudListing{}, err
	}
	if d.isSignedOut() {
		return api.CloudListing{}, signedOutErr(name)
	}
	if b.onb == nil {
		return api.CloudListing{}, fmt.Errorf("%w: this daemon cannot list the cloud", api.ErrUnavailable)
	}
	p := d.pairSnap()
	ents, err := b.onb.a.runner.ListEntries(ctx, p.Remote+":"+rel, docListArgs(p.Provider)...)
	if errors.Is(err, rclonecmd.ErrNotFound) {
		return api.CloudListing{}, fmt.Errorf("%w: the %s folder %q does not exist", api.ErrNotFound, cloudName(p.Provider), rel)
	}
	if err != nil {
		return api.CloudListing{}, err
	}
	b.signInWorks(d)
	cf := p.RemotePath
	out := api.CloudListing{Path: rel, CloudFolder: cf, Entries: make([]api.CloudEntry, 0, len(ents)),
		InsideCloudFolder: cf == "" || rel == cf || strings.HasPrefix(rel, cf+"/")}
	var states map[string]string
	if rel == cf {
		states = b.topLevelStates(ctx, name, d)
	}
	parent, base := splitCloud(cf)
	scope := cloudScope{d: d, p: p}
	_ = scope.load() // the listing never fails on this; writes load it again and do
	if dir, ok := scope.localPath(rel, true); ok {
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			out.LocalDir = dir
		}
	}
	if pr, err := b.binProvider(ctx, scope); err == nil {
		out.Bin = pr.Bin()
	}
	for _, e := range ents {
		ce := api.CloudEntry{Name: shownName(p.Provider, e), IsDir: e.IsDir, Size: e.Size, ModTime: e.ModTime,
			Locked: scope.locked(joinCloud(rel, e.Name), e.IsDir)}
		if isGoogleDoc(p.Provider, e) {
			ce.GoogleDoc, ce.Locked = true, api.LockedGoogleDoc
		}
		switch {
		case cf != "" && rel == parent && e.IsDir && e.Name == base:
			ce.Sync = "cloud_folder"
		case states != nil && e.IsDir:
			ce.Sync = states[e.Name]
		}
		out.Entries = append(out.Entries, ce)
	}
	sort.SliceStable(out.Entries, func(i, j int) bool {
		a, c := out.Entries[i], out.Entries[j]
		if a.IsDir != c.IsDir {
			return a.IsDir
		}
		return strings.ToLower(a.Name) < strings.ToLower(c.Name)
	})
	return out, nil
}

// topLevelStates gives "on" or "off" for the folders directly in the pair's
// cloud folder, from the folder switches (home folders in home mode). It
// returns nil if they cannot be told; the listing then shows no marks.
func (b *daemonBackend) topLevelStates(ctx context.Context, name string, d *pairDaemon) map[string]string {
	st := map[string]string{}
	mark := func(n, state string) {
		if state == "on" {
			st[n] = "on"
		} else {
			st[n] = "off"
		}
	}
	if d.pairSnap().HomeMode {
		l, err := b.HomeFolders(ctx, name)
		if err != nil {
			return nil
		}
		for _, f := range l.Folders {
			mark(f.Name, f.State)
		}
		return st
	}
	l, err := b.Folders(ctx, name)
	if err != nil {
		return nil
	}
	for _, f := range l.Folders {
		mark(f.Name, f.State)
	}
	return st
}
