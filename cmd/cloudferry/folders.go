package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/syncer"
)

// The folder-toggle API (FR-39, D-040). Everything that changes something is
// started by the user and runs under Syncer.RunIdle: no sync runs for the
// pair meanwhile (I5), and no sync is started by these calls except the one
// RunIdle asks for afterwards. Folders (the list) only reads.

// foldersTarget finds a linked pair and builds its manager and the pair-level request.
func (b *daemonBackend) foldersTarget(name string) (*pairDaemon, engine.LinkRequest, *units.Manager, pairPaths, error) {
	if d := b.find(name); d != nil && d.isSignedOut() { // D-053: nothing changes while signed out
		return nil, engine.LinkRequest{}, nil, pairPaths{}, signedOutErr(name)
	}
	if d := b.find(name); d != nil {
		if err := d.cloudChangeErr(); err != nil { // D-054: nothing changes while a rename is pending
			return nil, engine.LinkRequest{}, nil, pairPaths{}, err
		}
	}
	return b.foldersTargetRO(name)
}

// foldersTargetRO is foldersTarget for the calls that only read (the lists),
// which keep working while signed out.
func (b *daemonBackend) foldersTargetRO(name string) (*pairDaemon, engine.LinkRequest, *units.Manager, pairPaths, error) {
	d, err := b.lookup(name)
	if err != nil {
		return nil, engine.LinkRequest{}, nil, pairPaths{}, err
	}
	if b.onb == nil || b.check == nil {
		return nil, engine.LinkRequest{}, nil, pairPaths{}, fmt.Errorf("%w: this daemon cannot switch folders", api.ErrUnavailable)
	}
	if !d.isLinked() {
		return nil, engine.LinkRequest{}, nil, pairPaths{}, conflictErr("pair %q is not linked yet (link it first)", name)
	}
	local, problems := b.check(d.pairSnap())
	if problems != nil {
		return nil, engine.LinkRequest{}, nil, pairPaths{}, conflictErr("pair %q is refused: %s", name, strings.Join(problems, "; "))
	}
	a := b.onb.a
	pp := a.paths(name)
	pr := engine.LinkRequest{Local: local, Dest: dest(d.pairSnap()), WorkDir: pp.WorkDir, TrashRoot: pp.Trash, FiltersFile: pp.Filters, KeepBoth: keepBoth(d.pairSnap())}
	return d, pr, &units.Manager{Inner: a.runner, Lister: a.runner, HomeDir: a.env.Dirs.Home, HomeCheck: a.checkHome}, pp, nil
}

// genericTarget is foldersTarget for the generic folder-mode operations of
// D-040. A home mode pair (D-048) has its own switches (home-folders), so
// these are refused before anything is looked at, previewed or written.
func (b *daemonBackend) genericTarget(name string) (*pairDaemon, engine.LinkRequest, *units.Manager, pairPaths, error) {
	d, err := b.lookup(name)
	if err != nil {
		return nil, engine.LinkRequest{}, nil, pairPaths{}, err
	}
	if d.pair.HomeMode {
		return nil, engine.LinkRequest{}, nil, pairPaths{}, conflictErr("this pair syncs your home folder; use home-folders")
	}
	return b.foldersTarget(name)
}

// genericTargetRO is genericTarget for the lists.
func (b *daemonBackend) genericTargetRO(name string) (*pairDaemon, engine.LinkRequest, *units.Manager, pairPaths, error) {
	if d := b.find(name); d != nil && d.pair.HomeMode {
		return nil, engine.LinkRequest{}, nil, pairPaths{}, conflictErr("this pair syncs your home folder; use home-folders")
	}
	return b.foldersTargetRO(name)
}

// foldersErr maps a manager error to an API error: a refusal is a conflict.
func foldersErr(err error) error {
	var rf units.Refusal
	if errors.As(err, &rf) && !errors.Is(err, api.ErrConflict) {
		return conflictErr("%s", err.Error())
	}
	return err
}

// idle runs f while no sync can run. The wait is bounded by ctx; f gets the
// daemon's context, so a window that closes does not stop a link half-way.
func (b *daemonBackend) idle(ctx context.Context, d *pairDaemon, f func(c context.Context) error) error {
	var ferr error
	err := d.s.RunIdle(ctx, func() error { ferr = f(b.onb.ctx); return nil })
	d.dirs.bump()
	d.homesChanged() // home folders may have been switched on or off: watch and show them accordingly
	if err != nil {
		return fmt.Errorf("%w: waited too long for a running sync: %v", api.ErrUnavailable, err)
	}
	return foldersErr(ferr)
}

// Folders lists the top-level folders of a pair from both sides.
func (b *daemonBackend) Folders(ctx context.Context, name string) (_ api.FolderList, err error) {
	defer b.signInResult(name, &err)
	_, pr, m, _, err := b.genericTargetRO(name)
	if err != nil {
		return api.FolderList{}, err
	}
	mode, fs, err := m.List(ctx, pr)
	if err != nil {
		return api.FolderList{}, foldersErr(err)
	}
	if d := b.find(name); d != nil {
		b.signInWorks(d)
	}
	out := api.FolderList{Mode: mode, Folders: []api.FolderInfo{}}
	for _, f := range fs {
		out.Folders = append(out.Folders, api.FolderInfo{Name: f.Name, ID: f.ID, Where: f.Where, State: f.State, Reason: f.Reason, Outcome: f.Outcome, Home: f.Home})
	}
	return out, nil
}

// FoldersEnable turns a linked whole-mode pair into folder mode (D-040 (4)).
func (b *daemonBackend) FoldersEnable(ctx context.Context, name string, req api.FoldersEnableRequest) (_ api.FoldersEnableResult, err error) {
	defer b.signInResult(name, &err)
	d, pr, m, _, err := b.genericTarget(name)
	if err != nil {
		return api.FoldersEnableResult{}, err
	}
	if d.s.Status().Paused {
		return api.FoldersEnableResult{}, conflictErr("pair %q is paused; resume it first", name)
	}
	var res units.EnableResult
	err = b.idle(ctx, d, func(c context.Context) error {
		if st := d.s.Status(); st.State == syncer.StateBlocked {
			return conflictErr("pair %q is blocked (%s); fix that first", name, st.Reason)
		}
		// (a) one normal, not forced, whole-pair sync; it must end OK.
		syncWhole := b.syncHeldOK(d, name, "Folder mode was not enabled")
		var eerr error
		res, eerr = m.EnableFolders(c, pr, req.Off, syncWhole)
		return eerr
	})
	if err != nil {
		return api.FoldersEnableResult{}, err
	}
	return api.FoldersEnableResult{Linked: res.Linked, Off: res.Off, WholeKept: res.WholeKept}, nil
}

// syncHeldOK returns a function that runs one normal sync through the syncer
// (journal ack, history and status as for any sync) and fails unless it ends OK.
func (b *daemonBackend) syncHeldOK(d *pairDaemon, name, after string) func(context.Context) error {
	return func(c context.Context) error {
		r, err := d.s.SyncHeld(c)
		switch {
		case err != nil:
			return conflictErr("the normal sync before the change could not run: %v. %s", err, after)
		case r.Outcome != engine.OK:
			if ae := engine.AuthFailure(r.Outcome, r.Message); ae != nil {
				return ae
			}
			msg, said := failureText(r, name, d.pair.MaxDeletePercent)
			if said != "" {
				msg += " (rclone said: " + said + ")"
			}
			return conflictErr("the normal sync before the change did not finish OK: %s. %s", msg, after)
		}
		return nil
	}
}

// FoldersDisable turns a folder-mode pair back into a whole pair. Every folder
// that is off or new must be named in include_off; it becomes part of the whole
// sync after a first-link comparison that keeps both versions of differing
// files. User-started only (I1).
func (b *daemonBackend) FoldersDisable(ctx context.Context, name string, req api.FoldersDisableRequest) (_ api.FoldersDisableResult, err error) {
	defer b.signInResult(name, &err)
	d, pr, m, _, err := b.genericTarget(name)
	if err != nil {
		return api.FoldersDisableResult{}, err
	}
	if d.s.Status().Paused {
		return api.FoldersDisableResult{}, conflictErr("pair %q is paused; resume it first", name)
	}
	var res units.DisableResult
	err = b.idle(ctx, d, func(c context.Context) error {
		if st := d.s.Status(); st.State == syncer.StateBlocked {
			return conflictErr("pair %q is blocked (%s); fix that first", name, st.Reason)
		}
		var derr error
		res, derr = m.DisableFolders(c, pr, req.IncludeOff, b.syncHeldOK(d, name, "Folder mode was not changed"))
		return derr
	})
	if err != nil {
		return api.FoldersDisableResult{}, err
	}
	return api.FoldersDisableResult{Included: res.Included, UnitsKept: res.UnitsKept}, nil
}

// FolderPreview shows what switching a folder on would do (like LinkPreview).
func (b *daemonBackend) FolderPreview(ctx context.Context, name, folder string) (_ api.LinkPreview, err error) {
	defer b.signInResult(name, &err)
	d, pr, m, _, err := b.genericTarget(name)
	if err != nil {
		return api.LinkPreview{}, err
	}
	var pv engine.Preview
	err = b.idle(ctx, d, func(c context.Context) (err error) {
		pv, err = m.SwitchOnPreview(c, pr, folder)
		return err
	})
	if err != nil {
		if errors.Is(err, api.ErrConflict) || errors.Is(err, api.ErrUnavailable) {
			return api.LinkPreview{}, err
		}
		return api.LinkPreview{}, fmt.Errorf("could not preview switching %s on: %w. Nothing was uploaded, downloaded, renamed or deleted", folder, err)
	}
	out := apiPreview(d.pairSnap(), filepath.Join(pr.Local, folder), pv)
	out.Remote = dest(d.pairSnap()) + "/" + folder
	return out, nil
}

// FolderApply switches a folder on: a fresh first link of that folder with
// the token of the preview (I1: user-started, token checked by the engine).
func (b *daemonBackend) FolderApply(ctx context.Context, name, folder, token string) (_ api.Pair, err error) {
	defer b.signInResult(name, &err)
	d, pr, m, _, err := b.genericTarget(name)
	if err != nil {
		return api.Pair{}, err
	}
	err = b.idle(ctx, d, func(c context.Context) error {
		res, err := m.SwitchOnApply(c, pr, folder, token)
		b.noteReplaced(name, folder, res) // res names a replaced file only if it was replaced
		return err
	})
	b.noteLinkFailure(name, folder, err)
	if err != nil {
		return api.Pair{}, err
	}
	return b.pair(d), nil
}

// FolderOff switches a folder off. The cloud is never touched. If the delete
// guard blocked the pair only because of this folder, the pair is normal
// again and one normal (never forced) sync follows.
func (b *daemonBackend) FolderOff(ctx context.Context, name, folder string, req api.FolderOffRequest) (api.FolderOffResult, error) {
	d, pr, m, _, err := b.genericTarget(name)
	if err != nil {
		return api.FolderOffResult{}, err
	}
	return b.folderOff(ctx, d, pr, m, name, folder, req)
}

// folderOff does the work of FolderOff (also used by HomeFolderOff).
func (b *daemonBackend) folderOff(ctx context.Context, d *pairDaemon, pr engine.LinkRequest, m *units.Manager, name, folder string, req api.FolderOffRequest) (api.FolderOffResult, error) {
	var err error
	var res units.OffResult
	unblocked := false
	err = b.idle(ctx, d, func(context.Context) (err error) {
		res, err = m.SwitchOff(pr, folder, req.RemoveLocal)
		if err == nil && res.GuardCleared {
			unblocked = d.s.Unblock() // RunIdle asks for the sync afterwards
		}
		return err
	})
	if err != nil {
		return api.FolderOffResult{}, err
	}
	return api.FolderOffResult{RemovedLocal: res.RemovedLocal, TrashRun: res.TrashRun, Unblocked: unblocked, Warning: res.Warning}, nil
}

// HomeFolders lists the folders of the user's home folder that can be synced
// (D-046), with their on/off state.
func (b *daemonBackend) HomeFolders(ctx context.Context, name string) (_ api.HomeFolderList, err error) {
	defer b.signInResult(name, &err)
	d, pr, m, _, err := b.foldersTargetRO(name)
	if err != nil {
		return api.HomeFolderList{}, err
	}
	csnap := d.checks.snapshot() // checks first, then links: see decorate
	snap := d.links.snapshot()   // before the store is read, see snapshot
	if d.pair.HomeMode {
		l, err := b.homeModeList(ctx, d, pr, m)
		decorate(&l, snap, csnap)
		return l, err
	}
	mode, hf, err := m.ListHome(pr)
	if err != nil {
		return api.HomeFolderList{}, foldersErr(err)
	}
	out := api.HomeFolderList{Mode: mode, Folders: []api.HomeFolderInfo{}}
	for _, f := range hf {
		home := b.onb.a.env.Dirs.Home
		out.Folders = append(out.Folders, api.HomeFolderInfo{Name: f.Name, State: f.State, Reason: f.Reason, Note: f.Note, Outcome: f.Outcome,
			Where: "local", SizeBytes: b.sizeOf(filepath.Join(home, f.Name)), Suggested: suggestedNames(home)[f.Name]})
	}
	decorate(&out, snap, csnap)
	return out, nil
}

// HomeFolderPreview shows what switching a home folder on would do.
func (b *daemonBackend) HomeFolderPreview(ctx context.Context, name, folder string) (_ api.LinkPreview, err error) {
	defer b.signInResult(name, &err)
	d, pr, m, _, err := b.foldersTarget(name)
	if err != nil {
		return api.LinkPreview{}, err
	}
	if err := d.busyErr(folder); err != nil {
		return api.LinkPreview{}, err
	}
	var pv engine.Preview
	err = b.idle(ctx, d, func(c context.Context) (err error) {
		pv, err = m.HomePreview(c, pr, folder)
		return err
	})
	if err != nil {
		if errors.Is(err, api.ErrConflict) || errors.Is(err, api.ErrUnavailable) {
			return api.LinkPreview{}, err
		}
		return api.LinkPreview{}, fmt.Errorf("could not preview switching %s on: %w. Nothing was uploaded, downloaded, renamed or deleted", units.HomeName(folder), err)
	}
	d.links.rememberToken(folder, pv.Token)
	out := apiPreview(d.pairSnap(), filepath.Join(b.onb.a.env.Dirs.Home, folder), pv)
	out.Remote = dest(d.pairSnap()) + "/" + folder
	return out, nil
}

// HomeFolderApply queues the first link of a home folder with the token of its
// preview (I1) and returns at once; the link runs in the background (linkjobs.go).
func (b *daemonBackend) HomeFolderApply(ctx context.Context, name, folder, token string) (api.Pair, error) {
	d, pr, m, _, err := b.foldersTarget(name)
	if err != nil {
		return api.Pair{}, err
	}
	if err := b.enqueueLink(d, pr, m, folder, token); err != nil {
		return api.Pair{}, err
	}
	return b.pair(d), nil
}

// HomeFolderOff switches a home folder off. Neither the cloud nor the home
// folder is touched: there is no remove-local option for a home folder.
func (b *daemonBackend) HomeFolderOff(ctx context.Context, name, folder string) (api.FolderOffResult, error) {
	d, pr, m, _, err := b.foldersTarget(name)
	if err != nil {
		return api.FolderOffResult{}, err
	}
	if err := d.busyErr(folder); err != nil {
		return api.FolderOffResult{}, err
	}
	if st, serr := (units.Store{Dir: pr.WorkDir}).Load(); serr == nil {
		if i := slices.IndexFunc(st.Units, func(u units.Unit) bool { return u.Folder == folder }); i < 0 || st.Units[i].Home == "" {
			return api.FolderOffResult{}, conflictErr("%s is not a switched-on home folder", folder)
		}
	}
	return b.folderOff(ctx, d, pr, m, name, folder, api.FolderOffRequest{})
}
