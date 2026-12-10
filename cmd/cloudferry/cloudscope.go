package main

// What the Cloud tab may do with a cloud path of one pair (FR-45): which
// entries are locked and where their synced copy is. Cloud paths are relative
// to the root of the remote. Names are compared ignoring case and Unicode
// normalization: iCloud and OneDrive do, so a lock must too.

import (
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
)

func foldName(s string) string { return strings.ToLower(norm.NFC.String(s)) }

func joinCloud(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

// underCloud returns the part of rel below dir ("" if rel is dir).
func underCloud(dir, rel string) (string, bool) {
	if dir == "" {
		return rel, true
	}
	d, r := strings.Split(dir, "/"), strings.Split(rel, "/")
	if rel == "" || len(r) < len(d) {
		return "", false
	}
	for i := range d {
		if foldName(d[i]) != foldName(r[i]) {
			return "", false
		}
	}
	return strings.Join(r[len(d):], "/"), true
}

type cloudScope struct {
	d  *pairDaemon
	p  config.Pair
	st units.State
	// others are the other pairs that may use the same cloud drive: what they
	// sync is protected like the own folders.
	others []cloudScope
}

// all is the own scope and then those of the other pairs on the same drive.
func (s cloudScope) all() []cloudScope { return append([]cloudScope{s}, s.others...) }

// sameDrive reports whether two pairs may see the same cloud drive. Only two
// own remotes of another provider or of another known account surely do not: a
// configured remote can be any account, whatever its name.
func sameDrive(a, b cloudScope) bool {
	if !a.p.OwnRemote || !b.p.OwnRemote {
		return true
	}
	if a.p.Provider != b.p.Provider {
		return false
	}
	x, y := a.d.heldAccount(), b.d.heldAccount()
	return !knownAccount(x) || !knownAccount(y) || x == y
}

func knownAccount(id string) bool { return id != "" && id != unknownAccount }

// heldAccount is the account the pair uses, also while it is signed out.
func (d *pairDaemon) heldAccount() string {
	if d.sw == nil {
		return ""
	}
	d.sw.mu.Lock()
	defer d.sw.mu.Unlock()
	return d.sw.st.previousAccount()
}

// load reads which folders are switched on.
func (s *cloudScope) load() (err error) {
	s.st, err = units.Store{Dir: s.d.workDir}.Load()
	return err
}

func (s *cloudScope) unit(folder string) *units.Unit {
	if s.st.Mode != units.ModeUnits {
		return nil
	}
	for i, u := range s.st.Units {
		if foldName(u.Folder) == foldName(folder) {
			return &s.st.Units[i]
		}
	}
	return nil
}

// locked says why rel may not be renamed, moved or deleted ("" = it may).
func (s *cloudScope) locked(rel string, isDir bool) string {
	for _, x := range s.all() {
		if why := x.lockedByPair(rel, isDir); why != "" {
			return why
		}
	}
	return ""
}

func (s *cloudScope) lockedByPair(rel string, isDir bool) string {
	cf := s.p.RemotePath
	if cf != "" {
		if _, parentOrSelf := underCloud(rel, cf); rel == "" || parentOrSelf {
			return api.LockedCloudFolder
		}
	}
	for _, seg := range strings.Split(rel, "/") {
		if strings.HasPrefix(foldName(seg), ".cloudferry-") {
			return api.LockedMarker
		}
	}
	sub, ok := underCloud(cf, rel)
	if !ok || sub == "" || strings.Contains(sub, "/") || !isDir {
		return ""
	}
	if u := s.unit(sub); u != nil && u.On {
		return api.LockedSyncedFolder
	}
	if s.d.links.linking(sub) { // its first sync waits or runs
		return api.LockedSyncedFolder
	}
	return ""
}

// touches reports whether a change at rel can reach the synced area.
func (s *cloudScope) touches(rel string) bool {
	if _, ok := underCloud(s.p.RemotePath, rel); ok {
		return true
	}
	_, parent := underCloud(rel, s.p.RemotePath)
	return rel == "" || parent
}

// localPath is where the synced copy of rel belongs on this computer; ok is
// false if rel is not synced. It does not say that the file is there.
func (s *cloudScope) localPath(rel string, isDir bool) (string, bool) {
	sub, ok := underCloud(s.p.RemotePath, rel)
	if !ok {
		return "", false
	}
	if sub != "" {
		for _, seg := range strings.Split(sub, "/") {
			for _, pat := range s.p.IgnorePatterns() {
				if m, _ := path.Match(pat, seg); m {
					return "", false
				}
			}
		}
	}
	join := func(base, rest string) (string, bool) { return filepath.Join(base, filepath.FromSlash(rest)), true }
	if s.st.Mode != units.ModeUnits {
		if s.p.HomeMode || s.d.sw == nil || !s.d.isLinked() {
			return "", false
		}
		return join(s.p.Local, sub)
	}
	top, rest, _ := strings.Cut(sub, "/")
	rootOn := s.st.Root.On && s.st.Root.Linked
	if u := s.unit(top); u != nil && (isDir || rest != "") {
		switch {
		case !u.On || !u.Linked:
			return "", false
		case u.Home != "":
			return join(u.Home, rest)
		}
		return join(filepath.Join(s.p.Local, u.Folder), rest)
	}
	if (sub == "" && (!s.p.HomeMode || rootOn)) || (sub != "" && rest == "" && !isDir && rootOn) {
		return join(s.p.Local, sub)
	}
	return "", false
}

// linking reports whether the first sync of a folder waits or runs.
func (q *linkQueue) linking(folder string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.ContainsFunc(q.jobs, func(j *linkJob) bool { return foldName(j.key) == foldName(folder) })
}
