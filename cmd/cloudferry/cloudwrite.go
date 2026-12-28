package main

// New folder, rename, move and delete in the cloud (FR-45). Everything that
// can reach the synced area runs while no sync runs (I5), and the locks and
// the entries are checked there, from a fresh listing: the app is not trusted.
// Sync then does the rest: local files it removes go to CloudFerry's trash.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
)

const (
	cloudWaitForSync = 2 * time.Minute
	cloudWriteLimit  = 10 * time.Minute
	deleteTokenLife  = 10 * time.Minute
)

func protectedErr(rel, why string) error {
	what := map[string]string{
		api.LockedCloudFolder:  "the cloud folder CloudFerry syncs",
		api.LockedSyncedFolder: "a synced folder; switch it off first",
		api.LockedMarker:       "a file of CloudFerry",
	}[why]
	return fmt.Errorf("%w: %q is %s; nothing was changed", api.ErrProtected, rel, what)
}

// unlocked refuses the whole selection if one of its entries is locked.
func unlocked(s cloudScope, srcs []cloudSource) error {
	for _, src := range srcs {
		if why := s.locked(src.rel, src.isDir); why != "" {
			return protectedErr(src.rel, why)
		}
	}
	return nil
}

// cloudWrite runs f, which changes the cloud at paths. If that can reach the
// synced area f runs inside RunIdle; f gets the pair as it is then, and a
// context that outlives a closed window.
func (b *daemonBackend) cloudWrite(ctx context.Context, name string, paths []string, f func(context.Context, cloudScope) error) error {
	s, err := b.cloudAccess(name)
	if err != nil {
		return err
	}
	run := func() error {
		now, err := b.cloudAccess(name) // switches may have changed while waiting
		if err != nil {
			return err
		}
		if now.d.sw != nil {
			if err := now.d.cloudChangeErr(); err != nil {
				return err
			}
		}
		opctx, cancel := context.WithTimeout(b.onb.ctx, cloudWriteLimit)
		defer cancel()
		return f(opctx, now)
	}
	wctx, cancel := context.WithTimeout(ctx, cloudWaitForSync)
	defer cancel()
	var ferr error
	if err := b.holdSyncs(wctx, s, paths, func() { ferr = run() }); err != nil {
		return conflictErr("a sync is running; nothing was changed, try again when it is done")
	}
	return ferr
}

// CloudMkdir makes one new folder.
func (b *daemonBackend) CloudMkdir(ctx context.Context, name string, req api.CloudMkdirRequest) (_ api.CloudEntry, err error) {
	defer b.signInResult(name, &err)
	if err := api.CheckCloudPath(req.Path); err != nil {
		return api.CloudEntry{}, err
	}
	dir, base := splitCloud(req.Path)
	if err := api.CheckCloudName(base); err != nil {
		return api.CloudEntry{}, err
	}
	err = b.cloudWrite(ctx, name, []string{req.Path}, func(ctx context.Context, s cloudScope) error {
		if err := b.cloudFolder(ctx, s, dir); err != nil {
			return err
		}
		taken, err := b.cloudTaken(ctx, s, dir)
		if err != nil {
			return err
		}
		if _, err := freeName(taken, base, true, api.ConflictFail); err != nil {
			return err
		}
		return b.onb.a.runner.MakeDir(ctx, s.p.Remote+":"+req.Path)
	})
	if err != nil {
		return api.CloudEntry{}, err
	}
	return api.CloudEntry{Name: base, IsDir: true, Size: -1, ModTime: time.Now().UTC()}, nil
}

// canDirMove refuses to move folders on a cloud that would copy and delete.
func (b *daemonBackend) canDirMove(ctx context.Context, s cloudScope) error {
	ok, err := b.onb.a.runner.CanDirMove(ctx, s.p.Remote+":")
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: this cloud cannot rename or move a folder in one step", api.ErrRenameUnsupported)
	}
	return nil
}

// moveOne moves src to the free cloud path to.
func (b *daemonBackend) moveOne(ctx context.Context, s cloudScope, src cloudSource, to string) error {
	from, target := s.p.Remote+":"+src.rel, s.p.Remote+":"+to
	if src.isDir {
		return b.onb.a.runner.MoveDir(ctx, from, target)
	}
	return b.onb.a.runner.MoveFile(ctx, from, target, foldName(src.rel) == foldName(to))
}

// CloudRename renames one file or folder in place.
func (b *daemonBackend) CloudRename(ctx context.Context, name string, req api.CloudRenameRequest) (_ api.CloudEntry, err error) {
	defer b.signInResult(name, &err)
	if _, err := checkPaths([]string{req.Path}); err != nil {
		return api.CloudEntry{}, err
	}
	if err := api.CheckCloudName(req.NewName); err != nil {
		return api.CloudEntry{}, err
	}
	dir, _ := splitCloud(req.Path)
	if err := api.CheckCloudPath(joinCloud(dir, req.NewName)); err != nil {
		return api.CloudEntry{}, err
	}
	var out api.CloudEntry
	err = b.cloudWrite(ctx, name, []string{req.Path, joinCloud(dir, req.NewName)}, func(ctx context.Context, s cloudScope) error {
		b.moveMu.Lock() // two moves at once could put folders into each other
		defer b.moveMu.Unlock()
		srcs, err := b.cloudSources(ctx, s, []string{req.Path})
		if err != nil {
			return err
		}
		if err := unlocked(s, srcs); err != nil {
			return err
		}
		src := srcs[0]
		out = api.CloudEntry{Name: req.NewName, IsDir: src.isDir, Size: src.size, ModTime: time.Now().UTC()}
		if req.NewName == src.name {
			return nil
		}
		ents, err := b.cloudEntries(ctx, s, dir)
		if err != nil {
			return err
		}
		others := slices.DeleteFunc(ents, func(e rclonecmd.Entry) bool {
			return e.Name == src.name && !isGoogleDoc(s.p.Provider, e)
		})
		if doc, used := takenBy(s.p.Provider, others)[foldName(req.NewName)]; used {
			return takenErr(req.NewName, doc)
		}
		if src.isDir {
			if err := b.canDirMove(ctx, s); err != nil {
				return err
			}
		}
		return b.moveOne(ctx, s, src, joinCloud(dir, req.NewName))
	})
	if err != nil {
		return api.CloudEntry{}, err
	}
	return out, nil
}

// CloudMove moves a selection into another folder: all of it is checked before
// the first entry moves.
func (b *daemonBackend) CloudMove(ctx context.Context, name string, req api.CloudMoveRequest) (_ api.CloudMoveResult, err error) {
	defer b.signInResult(name, &err)
	var res api.CloudMoveResult
	if err := checkConflict(req.Conflict); err != nil {
		return res, err
	}
	paths, err := checkPaths(req.Paths)
	if err != nil {
		return res, err
	}
	if err := api.CheckCloudPath(req.DestDir); err != nil {
		return res, err
	}
	err = b.cloudWrite(ctx, name, append(paths, req.DestDir), func(ctx context.Context, s cloudScope) error {
		b.moveMu.Lock()
		defer b.moveMu.Unlock()
		srcs, err := b.cloudSources(ctx, s, paths)
		if err != nil {
			return err
		}
		if err := unlocked(s, srcs); err != nil {
			return err
		}
		if err := b.cloudFolder(ctx, s, req.DestDir); err != nil {
			return err
		}
		var moving []cloudSource
		for _, src := range srcs {
			if _, inside := underCloud(src.rel, req.DestDir); inside && src.isDir {
				return badRequest("%q cannot be moved into itself", src.rel)
			}
			if dir, _ := splitCloud(src.rel); dir != req.DestDir {
				moving = append(moving, src)
			}
		}
		taken, err := b.cloudTaken(ctx, s, req.DestDir)
		if err != nil {
			return err
		}
		names, err := freeNames(taken, moving, req.Conflict)
		if err != nil {
			return err
		}
		if err := checkTargets(req.DestDir, names); err != nil {
			return err
		}
		if slices.ContainsFunc(moving, func(c cloudSource) bool { return c.isDir }) {
			if err := b.canDirMove(ctx, s); err != nil {
				return err
			}
		}
		for i, src := range moving {
			if names[i] == "" {
				continue
			}
			if err := b.moveOne(ctx, s, src, joinCloud(req.DestDir, names[i])); err != nil {
				return fmt.Errorf("moved %d of %d, then stopped: %w", res.Moved, len(moving), err)
			}
			res.Moved++
		}
		return nil
	})
	return res, err
}

// deleteTokens are the previews that wait for a confirmation.
type deleteTokens struct {
	mu sync.Mutex
	m  map[string]pendingDelete
}

type pendingDelete struct {
	pair, remote, cloudFolder string
	paths                     []string
	snapshot                  string // what the user was shown
	expires                   time.Time
}

func (t *deleteTokens) put(p pendingDelete) (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[string]pendingDelete{}
	}
	for k, v := range t.m {
		if time.Now().After(v.expires) {
			delete(t.m, k)
		}
	}
	t.m[token] = p
	return token, nil
}

// peek is take without using the token up.
func (t *deleteTokens) peek(pair, token string) (pendingDelete, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	p, ok := t.m[token]
	return p, ok && p.pair == pair && time.Now().Before(p.expires)
}

// take gives a token out once.
func (t *deleteTokens) take(pair, token string) (pendingDelete, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	p, ok := t.m[token]
	if !ok || p.pair != pair {
		return pendingDelete{}, false
	}
	delete(t.m, token)
	return p, time.Now().Before(p.expires)
}

// binProvider is the pair's cloud if it has a recycle bin to delete into. The
// provider setting is not enough for a remote the user configured: its real type
// must match, or a delete could be for good.
func (b *daemonBackend) binProvider(ctx context.Context, s cloudScope) (provider.Provider, error) {
	if pr, ok := provider.Get(s.p.Provider); ok && pr.Bin() != "" {
		if s.p.OwnRemote {
			return pr, nil
		}
		t, err := b.onb.a.runner.RemoteType(ctx, s.p.Remote)
		if err != nil {
			return nil, err
		}
		if t == pr.BackendType() {
			return pr, nil
		}
	}
	return nil, conflictErr("this cloud has no recycle bin that CloudFerry knows of, so it does not delete there")
}

// inspectDelete counts what srcs hold and takes a fingerprint of it.
func (b *daemonBackend) inspectDelete(ctx context.Context, s cloudScope, srcs []cloudSource) (api.CloudDeletePreview, string, error) {
	var pv api.CloudDeletePreview
	var lines []string
	file := func(rel string, size int64, mod time.Time, doc bool) { // a document is never on the computer
		pv.Files++
		pv.Bytes += max(size, 0)
		lines = append(lines, fmt.Sprintf("f %q %d %d", rel, size, mod.UnixNano()))
		if !doc && slices.ContainsFunc(s.all(), func(x cloudScope) bool { return syncedCopy(x, rel) != "" }) {
			pv.LocalFiles++
		}
	}
	folder := func(rel string) {
		pv.Folders++
		lines = append(lines, fmt.Sprintf("d %q", rel))
	}
	for _, src := range srcs {
		if !src.isDir {
			file(src.rel, src.size, src.modTime, false)
			continue
		}
		folder(src.rel)
		ents, err := b.onb.a.runner.ListTree(ctx, s.p.Remote+":"+src.rel, docListArgs(s.p.Provider)...)
		if err != nil {
			return pv, "", err
		}
		for _, e := range ents {
			if e.IsDir {
				folder(src.rel + "/" + e.Name)
			} else {
				file(src.rel+"/"+e.Name, e.Size, e.ModTime, isGoogleDoc(s.p.Provider, e))
			}
		}
	}
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return pv, hex.EncodeToString(sum[:]), nil
}

// CloudDeletePreview deletes nothing; it says what CloudDelete would.
func (b *daemonBackend) CloudDeletePreview(ctx context.Context, name string, req api.CloudDeletePreviewRequest) (_ api.CloudDeletePreview, err error) {
	defer b.signInResult(name, &err)
	var none api.CloudDeletePreview
	s, err := b.cloudAccess(name)
	if err != nil {
		return none, err
	}
	pr, err := b.binProvider(ctx, s)
	if err != nil {
		return none, err
	}
	srcs, err := b.cloudSources(ctx, s, req.Paths)
	if err != nil {
		return none, err
	}
	if err := unlocked(s, srcs); err != nil {
		return none, err
	}
	pv, snapshot, err := b.inspectDelete(ctx, s, srcs)
	if err != nil {
		return none, err
	}
	paths := make([]string, len(srcs))
	for i, src := range srcs {
		paths[i] = src.rel
	}
	pv.Bin = pr.Bin()
	pv.Token, err = b.deletes.put(pendingDelete{pair: name, remote: s.p.Remote, cloudFolder: s.p.RemotePath,
		paths: paths, snapshot: snapshot, expires: time.Now().Add(deleteTokenLife)})
	return pv, err
}

// CloudDelete deletes what the preview showed, into the cloud's bin, if it is
// still the same.
func (b *daemonBackend) CloudDelete(ctx context.Context, name string, req api.CloudDeleteRequest) (_ api.CloudDeleteResult, err error) {
	defer b.signInResult(name, &err)
	var res api.CloudDeleteResult
	used := conflictErr("this delete was not confirmed in time or was done already; nothing was changed")
	p, ok := b.deletes.peek(name, req.Token)
	if !ok {
		return res, used
	}
	changed := conflictErr("what you selected has changed since you looked; nothing was deleted, look again")
	err = b.cloudWrite(ctx, name, p.paths, func(ctx context.Context, s cloudScope) error {
		// Used up only here: a delete refused because a sync runs can be tried again.
		if _, ok := b.deletes.take(name, req.Token); !ok {
			return used
		}
		if s.p.Remote != p.remote || s.p.RemotePath != p.cloudFolder {
			return changed
		}
		pr, err := b.binProvider(ctx, s)
		if err != nil {
			return err
		}
		srcs, err := b.cloudSources(ctx, s, p.paths)
		if err != nil {
			return err
		}
		if err := unlocked(s, srcs); err != nil {
			return err
		}
		_, snapshot, err := b.inspectDelete(ctx, s, srcs)
		if err != nil {
			return err
		}
		if snapshot != p.snapshot {
			return changed
		}
		for _, src := range srcs {
			del := b.onb.a.runner.DeleteFile
			if src.isDir {
				del = b.onb.a.runner.DeleteDir
			}
			if err := del(ctx, s.p.Remote+":"+src.rel, pr.DeleteArgs()...); err != nil {
				return fmt.Errorf("deleted %d of %d, then stopped: %w", res.Deleted, len(srcs), err)
			}
			res.Deleted++
		}
		return nil
	})
	return res, err
}
