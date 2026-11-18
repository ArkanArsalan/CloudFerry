package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/history"
	"github.com/ArkanArsalan/CloudFerry/internal/homemap"
	"github.com/ArkanArsalan/CloudFerry/internal/trash"
)

// opResolved is the history op of a resolved conflict (kind "conflict").
const opResolved = "resolved"

// History ops of "the newer version replaced the older one" (D-051): kind
// "conflict", op "replaced-local" or "replaced-cloud" (the side whose version
// won), path = the file, message = plain words. There is no conflict copy.
const opReplacedPrefix = "replaced-"

func replacedOp(winner string) string { return opReplacedPrefix + winner }

// replacedEntry is the history entry of one file replaced by its newer version.
func replacedEntry(t time.Time, pair, path, winner string) history.Entry {
	msg := "the newer version from this computer was kept; the older cloud version is in the trash"
	if winner == engine.SideCloud {
		msg = "the newer cloud version was kept; the older version on this computer is in the trash"
	}
	return history.Entry{Time: t, Pair: pair, Kind: history.KindConflict, Op: replacedOp(winner), Path: path, Message: msg}
}

// noteReplaced records the files a first sync replaced by their newer version
// (res.Transfers of an ApplyLink). folder is the top-level folder the link was
// for ("" for the pair root or the files directly in the home folder).
func (b *daemonBackend) noteReplaced(pair, folder string, res engine.Result) {
	if b.sink == nil {
		return
	}
	for _, t := range res.Transfers {
		if t.Op != engine.OpReplaced {
			continue
		}
		p := t.Path
		if folder != "" {
			p = path.Join(folder, p)
		}
		b.sink.store(replacedEntry(time.Now(), pair, p, t.Winner))
	}
}

// resolveWait bounds how long a resolve waits for a running sync (the client
// allows a little more).
const resolveWait = 50 * time.Second

func badRequest(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{api.ErrBadRequest}, args...)...)
}

// cleanRel checks that p is a clean relative slash path that stays inside the folder.
func cleanRel(what, p string) error {
	if p == "" || strings.ContainsAny(p, "\x00\\") || path.IsAbs(p) || path.Clean(p) != p || !filepath.IsLocal(p) {
		return badRequest("%s %q is not a clean path inside the folder", what, p)
	}
	return nil
}

// isConflictCopyOf reports whether cp is "<stem>.conflict<N><ext>" next to p.
func isConflictCopyOf(p, cp string) bool {
	if path.Dir(p) != path.Dir(cp) {
		return false
	}
	base, cbase := path.Base(p), path.Base(cp)
	ext := path.Ext(base)
	rest, ok := strings.CutPrefix(cbase, strings.TrimSuffix(base, ext)+".conflict")
	if !ok {
		return false
	}
	digits, ok := strings.CutSuffix(rest, ext)
	if !ok || digits == "" {
		return false
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// regularFile returns the file at local/rel, refusing a symlink anywhere on
// the way and anything that is not a regular file.
func regularFile(local, rel string) (string, error) {
	cur := local
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("%w: %s does not exist", api.ErrNotFound, rel)
		}
		if err != nil {
			return "", err
		}
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			return "", badRequest("%s goes through a symbolic link", rel)
		case i < len(parts)-1 && !fi.IsDir():
			return "", badRequest("%s is not inside a folder", rel)
		case i == len(parts)-1 && !fi.Mode().IsRegular():
			return "", badRequest("%s is not a regular file", rel)
		}
	}
	return cur, nil
}

// ResolveConflict keeps one version of a conflict. The other one is moved to
// the pair's trash, never deleted (I3), and only while no sync runs (I5); the
// next sync then carries the change to the cloud.
func (b *daemonBackend) ResolveConflict(ctx context.Context, req api.ResolveRequest) error {
	d, err := b.lookup(req.Pair)
	if err != nil {
		return err
	}
	switch req.Keep {
	case api.KeepOriginal, api.KeepCopy, api.KeepBoth:
	default:
		return badRequest("keep must be %q, %q or %q", api.KeepOriginal, api.KeepCopy, api.KeepBoth)
	}
	if err := cleanRel("path", req.Path); err != nil {
		return err
	}
	if err := cleanRel("copy", req.Copy); err != nil {
		return err
	}
	if !isConflictCopyOf(req.Path, req.Copy) {
		return badRequest("%q is not a conflict copy of %q", req.Copy, req.Path)
	}
	if b.check == nil {
		return fmt.Errorf("%w: resolving conflicts is not available", api.ErrUnavailable)
	}
	if req.Keep == api.KeepBoth && b.hist == nil {
		return fmt.Errorf("%w: the history store could not be opened, so \"keep both\" cannot be recorded", api.ErrUnavailable)
	}
	ctx, cancel := context.WithTimeout(ctx, resolveWait)
	defer cancel()
	err = d.s.RunIdle(ctx, func() error {
		local, problems := b.check(d.pairSnap())
		if problems != nil {
			return fmt.Errorf("%w: pair %q is refused: %s", api.ErrConflict, req.Pair, strings.Join(problems, "; "))
		}
		// A conflict inside a home folder (D-046) lives there, not under the pair's local folder.
		base, home, err := b.conflictBase(d, local, req.Path)
		if err != nil {
			return err
		}
		orig, err := regularFile(base.root, base.rel)
		if err != nil {
			return err
		}
		cbase, _, err := b.conflictBase(d, local, req.Copy)
		if err != nil {
			return err
		}
		cp, err := regularFile(cbase.root, cbase.rel)
		if err != nil {
			return err
		}
		switch req.Keep {
		case api.KeepOriginal:
			err = discard(d.trashRoot, req.Copy, cp, home)
		case api.KeepCopy:
			err = discard(d.trashRoot, req.Path, orig, home)
			if err == nil {
				if err = os.Rename(cp, orig); err != nil {
					err = fmt.Errorf("the original was moved to the trash but the copy could not take its name: %w", err)
				}
			}
		}
		if err != nil {
			return err
		}
		if b.hist != nil {
			e := history.Entry{Time: time.Now(), Pair: req.Pair, Kind: history.KindConflict, Op: opResolved, Path: req.Copy, Message: "kept " + req.Keep}
			if herr := b.hist.Add(e); herr != nil && req.Keep == api.KeepBoth {
				return fmt.Errorf("cannot record the decision: %w", herr)
			}
		}
		if d.ft != nil {
			d.ft.RemoveConflict(req.Copy)
		}
		return nil
	})
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return fmt.Errorf("%w: a sync is still running; try again in a moment", api.ErrUnavailable)
	}
	return err
}

// conflictFile is a pair-relative path split into the folder it lives in and
// the path inside that folder.
type conflictFile struct{ root, rel string }

// conflictBase finds where the pair-relative path rel lives: in a switched-on
// home folder (after the home folder passes its path checks again; home is
// then its resolved path) or in the pair's local folder (home is "").
func (b *daemonBackend) conflictBase(d *pairDaemon, local, rel string) (f conflictFile, home string, err error) {
	name, rest, _ := strings.Cut(rel, "/")
	home, ok := d.homes.Get()[name]
	if !ok {
		return conflictFile{local, rel}, "", nil
	}
	if rest == "" {
		return f, "", badRequest("%q is a folder, not a file", rel)
	}
	if b.homeCheck == nil {
		return f, "", fmt.Errorf("%w: home folders cannot be checked here", api.ErrUnavailable)
	}
	if real, err := b.homeCheck(d.workDir, name); err != nil || real != home {
		return f, "", fmt.Errorf("%w: home folder %s is not safe to use now (%v)", api.ErrConflict, name, err)
	}
	return conflictFile{home, rest}, home, nil
}

// discard moves one file into a new run directory of the trash. home is the
// resolved path of the home folder the file belongs to, or "": the run is
// marked so that restoring it goes back there.
func discard(trashRoot, rel, src, home string) error {
	t := trash.Trash{Root: trashRoot}
	id, err := t.NewRun()
	if err != nil {
		return err
	}
	if home != "" {
		if err := units.MarkHomeRun(trashRoot, id, homemap.Top(rel), home); err != nil {
			os.Remove(filepath.Join(trashRoot, id))
			return err
		}
	}
	return t.Move(id, rel, src)
}

// apiConfig is the API view of the validated config. It copies only settings:
// no rclone config path and no credentials.
func apiConfig(cfg *config.Config, cfgPath string) api.Config {
	out := api.Config{ConfigPath: cfgPath, Pairs: []api.ConfigPair{},
		Daemon: api.ConfigDaemon{Notifications: cfg.Daemon.Notifications, AutoStart: cfg.Daemon.AutoStart, RcloneMode: "advanced"}}
	if cfg.Daemon.OwnConfig {
		out.Daemon.RcloneMode = "own"
		enc, _ := rclonecmd.ConfigIsEncrypted(cfg.Daemon.RcloneConfig)
		out.Daemon.RcloneConfigEncrypted = &enc
	}
	for _, p := range cfg.Pairs {
		retention := "forever"
		if !p.TrashForever {
			retention = fmt.Sprintf("%dd", int(p.TrashRetention.Hours()/24))
			if p.TrashRetention%(24*time.Hour) != 0 {
				retention = p.TrashRetention.String()
			}
		}
		out.Pairs = append(out.Pairs, api.ConfigPair{
			Name: p.Name, Local: p.Local, Remote: dest(p), Provider: p.Provider,
			Debounce: int(p.Debounce.Seconds()), MaxWait: int(p.MaxWait.Seconds()), PollInterval: int(p.PollInterval.Seconds()),
			MaxDeletePercent: p.MaxDeletePercent, TrashRetention: retention, Ignore: p.IgnorePatterns(), Conflicts: p.Conflicts,
		})
	}
	return out
}

func (b *daemonBackend) Config() api.Config {
	b.mu.RLock()
	cfg := b.cfg
	b.mu.RUnlock()
	if cfg == nil {
		return api.Config{ConfigPath: b.path}
	}
	return apiConfig(cfg, b.path)
}
