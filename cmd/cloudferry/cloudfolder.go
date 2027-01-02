package main

// Rename or switch the pair's iCloud folder (D-054). Nothing here deletes a
// file on either side; the old cloud folder of a switch is never touched.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
)

// cloudMove is the intent of a rename, written to the pair state file BEFORE
// the folder is moved in the cloud (D-054). Step is "moving" until the move was
// verified, then "moved".
type cloudMove struct {
	Old  string `json:"old"`
	New  string `json:"new"`
	Step string `json:"step"`
	Note string `json:"note,omitempty"` // set when a restart could not resolve it
}

// note is what to tell the user while the rename is unresolved ("" for nil).
func (m *cloudMove) note() string {
	if m == nil {
		return ""
	}
	if m.Note != "" {
		return m.Note
	}
	return fmt.Sprintf("Renaming the cloud folder %q to %q is not finished. CloudFerry finishes or undoes it when it starts again; nothing syncs until then.", m.Old, m.New)
}

func (d *pairDaemon) moveNote() string {
	d.sw.mu.Lock()
	defer d.sw.mu.Unlock()
	return d.sw.st.CloudMove.note()
}

// pairSnap returns a copy of the pair settings; remote_path can change while
// the daemon runs (rename or switch), so readers take a copy.
func (d *pairDaemon) pairSnap() config.Pair {
	d.pmu.RLock()
	defer d.pmu.RUnlock()
	return d.pair
}

// cloudChangeErr is the error for a check or link that must wait because the
// iCloud folder is being renamed or switched, or a rename is unresolved ("" ok).
func (d *pairDaemon) cloudChangeErr() error {
	cl := cloudName(d.pairSnap().Provider)
	if d.changingCloud.Load() {
		return conflictErr("the "+cl+" folder of pair %q is being changed; try again when that is done", d.pair.Name)
	}
	if note := d.moveNote(); note != "" {
		return conflictErr("%s", note)
	}
	return nil
}

// setMove stores (or, with nil, clears) the intent in the pair state file.
func (d *pairDaemon) setMove(m *cloudMove) error {
	d.sw.mu.Lock()
	defer d.sw.mu.Unlock()
	old := d.sw.st.CloudMove
	d.sw.st.CloudMove = m
	if err := d.sw.write(d.s.Status()); err != nil {
		d.sw.st.CloudMove = old
		return fmt.Errorf("cannot save the rename in the state file: %w", err)
	}
	return nil
}

// cfgEditMu serialises edits of the config file made by this file.
var cfgEditMu sync.Mutex

// splitCloud splits "a/b/c" into the parent "a/b" and the name "c".
func splitCloud(p string) (parent, base string) {
	i := strings.LastIndex(p, "/")
	if i < 0 {
		return "", p
	}
	return p[:i], p[i+1:]
}

// cloudHas reports whether an entry named like p exists in the cloud (exact
// name, or with fold also a name that differs only in capitals).
func (a *app) cloudHas(ctx context.Context, remote, p string, fold bool) (bool, error) {
	parent, base := splitCloud(p)
	names, err := a.runner.ListNames(ctx, remote+":"+parent)
	if err != nil {
		return false, err
	}
	for _, n := range names {
		if n == base || fold && strings.EqualFold(n, base) {
			return true, nil
		}
	}
	return false, nil
}

// editRemotePath returns the config text with remote_path of the named pair
// set to newPath. The result is parsed again and must differ from the old
// config in that one value only.
func (a *app) editRemotePath(name, newPath string) (string, error) {
	old, err := os.ReadFile(a.cfgPath)
	if err != nil {
		return "", fmt.Errorf("cannot read the config file %s: %w", a.cfgPath, err)
	}
	oldCfg, err := config.ParseAllowEmpty(old, a.env)
	if err != nil {
		return "", conflictErr("the config file %s has problems, fix it first: %v", a.cfgPath, err)
	}
	idx := -1
	for i, p := range oldCfg.Pairs {
		if p.Name == name {
			idx = i
		}
	}
	if idx < 0 {
		return "", fmt.Errorf("there is no pair %q in %s", name, a.cfgPath)
	}
	text := setRemotePathText(string(old), idx, newPath)
	newCfg, err := config.Parse([]byte(text), a.env)
	if err != nil {
		var ve *config.ValidationError
		if errors.As(err, &ve) {
			return "", badRequest("%s", ve.Error())
		}
		return "", err
	}
	if len(newCfg.Pairs) != len(oldCfg.Pairs) || newCfg.Pairs[idx].RemotePath != newPath {
		return "", badRequest("the folder name could not be set as given")
	}
	for i := range newCfg.Pairs {
		want := oldCfg.Pairs[i]
		if i == idx {
			want.RemotePath = newPath
		}
		if fmt.Sprintf("%+v", newCfg.Pairs[i]) != fmt.Sprintf("%+v", want) {
			return "", fmt.Errorf("the config file could not be changed safely: edit remote_path by hand")
		}
	}
	return text, nil
}

// setRemotePathText sets (or adds) remote_path in the idx-th [[pair]] block.
func setRemotePathText(text string, idx int, newPath string) string {
	return setPairText(text, idx, "remote_path", newPath)
}

// setPairText sets (or adds) the string key in the idx-th [[pair]] block.
func setPairText(text string, idx int, key, value string) string {
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	lines := strings.SplitAfter(text, "\n")
	n, start, end := -1, -1, len(lines)
	for i, l := range lines {
		t := strings.TrimSpace(l)
		switch {
		case t == "[[pair]]":
			n++
			if n == idx {
				start = i
			} else if n > idx {
				end = i
			}
		case start >= 0 && n == idx && strings.HasPrefix(t, "["):
			end = i
		}
		if end != len(lines) {
			break
		}
	}
	if start < 0 {
		return text
	}
	line := key + " = " + tomlString(value) + "\n"
	for i := start + 1; i < end; i++ {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, key) && strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(t, key)), "=") {
			lines[i] = line
			return strings.Join(lines, "")
		}
	}
	lines[start] += line
	return strings.Join(lines, "")
}

// saveRemotePath writes the new remote_path to the config file (atomically)
// and updates the in-memory configuration. It does nothing to the file when it
// already says newPath.
func (a *app) saveRemotePath(name, newPath string) error {
	cfgEditMu.Lock()
	defer cfgEditMu.Unlock()
	cur, err := os.ReadFile(a.cfgPath)
	if err != nil {
		return fmt.Errorf("cannot read the config file %s: %w", a.cfgPath, err)
	}
	if c, perr := config.ParseAllowEmpty(cur, a.env); perr == nil {
		for _, p := range c.Pairs {
			if p.Name == name && p.RemotePath == newPath {
				a.setRemotePathMem(name, newPath)
				return nil
			}
		}
	}
	text, err := a.editRemotePath(name, newPath)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(a.cfgPath, []byte(text)); err != nil {
		return fmt.Errorf("cannot write the config file %s: %w", a.cfgPath, err)
	}
	a.setRemotePathMem(name, newPath)
	return nil
}

// setRemotePathMem updates remote_path of the pair in the loaded configs.
func (a *app) setRemotePathMem(name, newPath string) {
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	if a.cfg != nil {
		for i := range a.cfg.Pairs {
			if a.cfg.Pairs[i].Name == name {
				a.cfg.Pairs[i].RemotePath = newPath
			}
		}
	}
	if a.resolvedCfg != nil {
		next := *a.resolvedCfg
		next.Pairs = append([]config.Pair(nil), next.Pairs...)
		for i := range next.Pairs {
			if next.Pairs[i].Name == name {
				next.Pairs[i].RemotePath = newPath
			}
		}
		a.resolvedCfg = &next
	}
}

// moveRecordsResult says what finishCloudMove did to the sync records.
type moveRecordsResult struct {
	Reset   bool     // the records could not be carried over: every folder is off and needs a new check
	Folders []string // the folders that were on before a reset
	RootOn  bool     // the files directly in the home folder were on before a reset
}

// finishCloudMove is steps 6 and 7 of a rename: save remote_path, then move
// the bisync listings of every unit to the names of the new path. If the
// listings cannot be moved, every switched-on folder is set back to "needs a
// check" (records moved aside, never deleted).
func (a *app) finishCloudMove(name, workDir, oldPath, newPath string) (moveRecordsResult, error) {
	var res moveRecordsResult
	if err := a.saveRemotePath(name, newPath); err != nil {
		return res, err
	}
	if err := units.MoveListings(workDir, oldPath, newPath); err != nil {
		folders, rootOn, rerr := units.ResetForNewCloudFolder(workDir)
		if rerr != nil {
			return res, fmt.Errorf("the sync records could not be moved (%v) or reset (%v)", err, rerr)
		}
		return moveRecordsResult{Reset: true, Folders: folders, RootOn: rootOn}, nil
	}
	return res, nil
}

// resolveCloudMove settles a rename that a crash left behind (D-054): the
// new folder exists and the old one does not: finish it; the old exists and
// the new does not: roll it back (the config still names the old one); both
// or neither: keep the pair paused with a message. The pair state is updated
// and written; the returned pair has the right remote_path.
func (a *app) resolveCloudMove(p config.Pair, st pairState, log *slog.Logger) (config.Pair, pairState) {
	cl := cloudName(p.Provider)
	mv := st.CloudMove
	if mv == nil {
		return p, st
	}
	pp := a.paths(p.Name)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	needsYou := func(msg string) (config.Pair, pairState) {
		m := *mv
		m.Note = msg
		st.CloudMove = &m
		_ = writeState(pp.State, st)
		log.Warn(msg, "pair", p.Name)
		return p, st
	}
	oldThere, e1 := a.cloudHas(ctx, p.Remote, mv.Old, false)
	newThere, e2 := a.cloudHas(ctx, p.Remote, mv.New, false)
	if e1 != nil || e2 != nil {
		return needsYou(fmt.Sprintf("CloudFerry could not look in "+cl+" to finish renaming %q to %q (%v). Nothing syncs until it can; it tries again at the next start.", mv.Old, mv.New, errors.Join(e1, e2)))
	}
	switch {
	case newThere && !oldThere:
		if _, err := a.finishCloudMove(p.Name, pp.WorkDir, mv.Old, mv.New); err != nil {
			return needsYou(fmt.Sprintf("The "+cl+" folder was renamed to %q but CloudFerry could not finish (%v). Nothing syncs until it does; it tries again at the next start.", mv.New, err))
		}
		p.RemotePath = mv.New
		log.Info("finished the rename of the "+cl+" folder", "pair", p.Name, "old", mv.Old, "new", mv.New)
	case oldThere && !newThere && p.RemotePath == mv.Old:
		log.Info("rolled back an unfinished rename of the "+cl+" folder: nothing had moved", "pair", p.Name, "old", mv.Old, "new", mv.New)
	case oldThere && newThere:
		return needsYou(fmt.Sprintf("Both %q and %q exist in "+cl+", so CloudFerry cannot tell how far the rename got. Look at both folders in "+cl+", then restart CloudFerry"+restartHow+". Nothing syncs and nothing is deleted.", mv.Old, mv.New))
	default:
		return needsYou(fmt.Sprintf("Neither %q nor %q was found in "+cl+" (or the config does not name the old one). Look in "+cl+", then restart CloudFerry"+restartHow+". Nothing syncs and nothing is deleted.", mv.Old, mv.New))
	}
	st.CloudMove = nil
	_ = writeState(pp.State, st)
	return p, st
}

// cloudTarget validates a rename or switch request. On success the pair is
// marked as changing its cloud folder (checks and links refuse meanwhile); the
// caller must call done() when the change is over.
func (b *daemonBackend) cloudTarget(name, newName string) (d *pairDaemon, np string, done func(), err error) {
	d, err = b.lookup(name)
	if err != nil {
		return nil, "", nil, err
	}
	cl := cloudName(d.pairSnap().Provider)
	if !d.changingCloud.CompareAndSwap(false, true) {
		return nil, "", nil, conflictErr("the "+cl+" folder of pair %q is already being changed", name)
	}
	var once sync.Once
	done = func() { once.Do(func() { d.changingCloud.Store(false) }) }
	if np, err = b.cloudTargetChecks(d, name, newName); err != nil {
		done()
		return nil, "", nil, err
	}
	return d, np, done, nil
}

func (b *daemonBackend) cloudTargetChecks(d *pairDaemon, name, newName string) (string, error) {
	cl := cloudName(d.pairSnap().Provider)
	if b.onb == nil {
		return "", fmt.Errorf("%w: this daemon cannot change the "+cl+" folder", api.ErrUnavailable)
	}
	if d.isSignedOut() || d.signingOut.Load() { // D-053: no cloud change while signed out
		return "", signedOutErr(name)
	}
	if !d.pair.HomeMode {
		return "", conflictErr("the %s folder can only be changed for a pair that syncs your home folder", cl)
	}
	if note := d.moveNote(); note != "" {
		return "", conflictErr("%s", note)
	}
	if hasControl(newName) || strings.TrimSpace(newName) == "" {
		return "", badRequest("the folder name must not be empty or contain control characters")
	}
	np, err := config.CleanRemotePath(newName)
	if err != nil {
		return "", badRequest("the folder name is not usable: %v", err)
	}
	cur := d.pair.RemotePath
	lo, ln := strings.ToLower(cur), strings.ToLower(np)
	switch {
	case lo == ln:
		return "", badRequest("%q is the folder CloudFerry already uses", cur)
	case strings.HasPrefix(ln, lo+"/") || strings.HasPrefix(lo, ln+"/"):
		return "", badRequest("the new folder must not be inside the current one, or the other way round")
	}
	if l := d.activeLabel(); l != "" {
		return "", conflictErr("wait until %s is done or cancel it, then try again", l)
	}
	return np, nil
}

// pauseIdle pauses the pair, waits until no sync runs (I5) and runs f. When f
// reports clean=true the previous paused state comes back; otherwise the pair
// stays paused.
func (b *daemonBackend) pauseIdle(ctx context.Context, d *pairDaemon, f func() (clean bool, err error)) error {
	wasPaused := d.s.Status().Paused
	if err := d.setPaused(true); err != nil {
		return err
	}
	d.s.Pause()
	var clean bool
	var ferr error
	if err := d.s.RunIdle(ctx, func() error { clean, ferr = f(); return nil }); err != nil {
		if !wasPaused {
			_ = d.setPaused(false)
			d.s.Resume()
		}
		return fmt.Errorf("%w: waiting for the running sync was interrupted; nothing was changed", api.ErrConflict)
	}
	if (ferr == nil || clean) && !wasPaused && d.moveNote() == "" {
		if err := d.setPaused(false); err == nil {
			d.s.Resume()
		}
	}
	return ferr
}

// afterCloudChange refreshes what depends on the cloud folder.
func (b *daemonBackend) afterCloudChange(d *pairDaemon) {
	d.dropFinishedChecks()
	d.dirs.bump()
	d.homesChanged()
	b.publishState(d)
}

// dropFinishedChecks forgets the checks that wait for the user and the link
// tokens: they were made against the old folder and must not be applied. No
// queued or running check exists here (cloudTarget refused those).
func (d *pairDaemon) dropFinishedChecks() {
	q := &d.checks
	q.mu.Lock()
	keep := q.jobs[:0]
	for _, j := range q.jobs {
		if j.state == checkDone {
			j.cancel()
			continue
		}
		keep = append(keep, j)
	}
	q.jobs = keep
	q.persistLocked()
	q.mu.Unlock()
	d.links.mu.Lock()
	d.links.tokens, d.links.quick = nil, nil
	d.links.mu.Unlock()
}

// queueRechecks queues a new check for every folder that was on.
func (b *daemonBackend) queueRechecks(d *pairDaemon, res moveRecordsResult) {
	if !res.Reset {
		return
	}
	ctx := b.onb.ctx
	for _, f := range res.Folders {
		if _, err := b.HomeFolderCheck(ctx, d.pair.Name, f, api.CheckRequest{}); err != nil {
			b.onb.log.Warn("could not queue the new check", "pair", d.pair.Name, "folder", f, "error", err.Error())
		}
	}
	if res.RootOn {
		if _, err := b.HomeFilesCheck(ctx, d.pair.Name, api.CheckRequest{}); err != nil {
			b.onb.log.Warn("could not queue the new check of the files in the home folder", "pair", d.pair.Name, "error", err.Error())
		}
	}
}

// useNewPath points the running pair at newPath.
func (b *daemonBackend) useNewPath(d *pairDaemon, newPath string) error {
	if err := d.s.SetDest(d.pairSnap().Remote + ":" + newPath); err != nil {
		return err
	}
	d.pmu.Lock()
	d.pair.RemotePath = newPath
	d.pmu.Unlock()
	b.mu.Lock()
	if b.cfg != nil && b.cfg != b.onb.a.cfg {
		cp := *b.cfg
		cp.Pairs = append([]config.Pair(nil), cp.Pairs...)
		for i := range cp.Pairs {
			if cp.Pairs[i].Name == d.pair.Name {
				cp.Pairs[i].RemotePath = newPath
			}
		}
		b.cfg = &cp
	}
	b.mu.Unlock()
	return nil
}

// CloudFolderRename renames the pair's iCloud folder in the cloud (D-054).
func (b *daemonBackend) CloudFolderRename(ctx context.Context, name, newName string) (_ api.Pair, err error) {
	defer b.signInResult(name, &err)
	d, newPath, done, err := b.cloudTarget(name, newName)
	if err != nil {
		return api.Pair{}, err
	}
	defer done()
	cl := cloudName(d.pairSnap().Provider)
	a := b.onb.a
	remote, old := d.pairSnap().Remote, d.pairSnap().RemotePath
	if _, err := a.editRemotePath(name, newPath); err != nil { // the config change is valid, before anything moves
		return api.Pair{}, err
	}
	can, err := a.runner.CanDirMove(ctx, remote+":")
	if err != nil {
		return api.Pair{}, fmt.Errorf("cannot ask "+cl+" whether it can rename a folder: %w", err)
	}
	if !can {
		return api.Pair{}, fmt.Errorf("%w: "+cl+" cannot rename a folder in one step here, so it cannot be renamed safely. Use \"Use another folder\" (switch) instead: it keeps the old folder and checks your files against the new one", api.ErrRenameUnsupported)
	}
	if there, err := a.cloudHas(ctx, remote, old, false); err != nil {
		return api.Pair{}, fmt.Errorf("cannot look in "+cl+": %w", err)
	} else if !there {
		return api.Pair{}, conflictErr("the folder %q is not in "+cl+" yet, so there is nothing to rename. Use \"Use another folder\" instead", old)
	}
	if there, err := a.cloudHas(ctx, remote, newPath, true); err != nil {
		return api.Pair{}, fmt.Errorf("cannot look in "+cl+": %w", err)
	} else if there {
		return api.Pair{}, conflictErr("something named %q (or the same name in other capitals) already exists in "+cl+". Choose another name, or use \"Use another folder\" to merge with it", newPath)
	}
	if err := a.checkNoDocNamed(ctx, d.pairSnap(), newPath); err != nil {
		return api.Pair{}, err
	}
	var res moveRecordsResult
	err = b.pauseIdle(ctx, d, func() (bool, error) {
		var clean bool
		clean, res, err = b.doRename(ctx, d, old, newPath)
		return clean, err
	})
	if err != nil {
		return api.Pair{}, err
	}
	done() // the re-checks below are new checks and must be allowed
	b.afterCloudChange(d)
	b.queueRechecks(d, res)
	return b.pair(d), nil
}

// doRename runs while no sync can run. clean reports that nothing changed
// when err != nil (the pair may go back to its paused state).
func (b *daemonBackend) doRename(ctx context.Context, d *pairDaemon, old, newPath string) (clean bool, res moveRecordsResult, err error) {
	cl := cloudName(d.pairSnap().Provider)
	a := b.onb.a
	remote := d.pairSnap().Remote
	mctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Minute) // a started move is finished, even if the caller leaves
	defer cancel()
	if err := d.setMove(&cloudMove{Old: old, New: newPath, Step: "moving"}); err != nil { // the intent first
		return true, res, err
	}
	mvErr := a.runner.MoveDir(mctx, remote+":"+old, remote+":"+newPath)
	oldThere, e1 := a.cloudHas(mctx, remote, old, false)
	newThere, e2 := a.cloudHas(mctx, remote, newPath, false)
	switch {
	case e1 != nil || e2 != nil:
		_ = b.signInError(d, errors.Join(e1, e2)) // flag only: the message below matters more
		return false, res, fmt.Errorf(cl+" was asked to rename the folder but CloudFerry could not check the result (%v). Nothing syncs until you restart CloudFerry"+restartHow+", which looks again; nothing was deleted", errors.Join(e1, e2))
	case oldThere && !newThere:
		reason := cl + " did not do it"
		if mvErr != nil {
			reason = mvErr.Error()
		}
		_ = d.setMove(nil)
		if authFailureOf(mvErr) != nil {
			return true, res, mvErr
		}
		return true, res, fmt.Errorf("the folder could not be renamed in "+cl+": %s. Nothing was changed", reason)
	case oldThere || !newThere:
		return false, res, fmt.Errorf("after the rename both or neither of %q and %q exist in "+cl+". Nothing syncs and nothing was deleted; look at both folders in "+cl+", then restart CloudFerry"+restartHow, old, newPath)
	}
	// verified: the new folder is there and the old one is gone
	if err := d.setMove(&cloudMove{Old: old, New: newPath, Step: "moved"}); err != nil {
		return false, res, err
	}
	res, err = a.finishCloudMove(d.pair.Name, d.workDir, old, newPath)
	if err != nil {
		return false, res, fmt.Errorf("the folder was renamed in "+cl+" but CloudFerry could not finish (%v). Nothing syncs until you restart CloudFerry"+restartHow+", which finishes it", err)
	}
	if err := b.useNewPath(d, newPath); err != nil {
		return false, res, err
	}
	if err := d.setMove(nil); err != nil {
		return false, res, err
	}
	return true, res, nil
}

// CloudFolderSwitch makes the pair use another iCloud folder (D-054). The
// folder is created when it is missing; the old one is never touched.
func (b *daemonBackend) CloudFolderSwitch(ctx context.Context, name, newName string) (_ api.Pair, err error) {
	defer b.signInResult(name, &err)
	d, newPath, done, err := b.cloudTarget(name, newName)
	if err != nil {
		return api.Pair{}, err
	}
	defer done()
	cl := cloudName(d.pairSnap().Provider)
	a := b.onb.a
	remote := d.pairSnap().Remote
	if _, err := a.editRemotePath(name, newPath); err != nil {
		return api.Pair{}, err
	}
	exact, err := a.cloudHas(ctx, remote, newPath, false)
	if err != nil {
		return api.Pair{}, fmt.Errorf("cannot look in "+cl+": %w", err)
	}
	if !exact {
		if fold, err := a.cloudHas(ctx, remote, newPath, true); err == nil && fold {
			return api.Pair{}, conflictErr("a folder that differs from %q only in capitals exists in "+cl+"; type its name exactly", newPath)
		}
		if err := a.checkNoDocNamed(ctx, d.pairSnap(), newPath); err != nil {
			return api.Pair{}, err
		}
	}
	var res moveRecordsResult
	err = b.pauseIdle(ctx, d, func() (bool, error) {
		if !exact {
			if err := a.runner.MakeDir(ctx, remote+":"+newPath); err != nil {
				return true, fmt.Errorf("cannot create the folder in "+cl+": %w. Nothing was changed", err)
			}
		}
		folders, rootOn, err := units.ResetForNewCloudFolder(d.workDir) // records first: a crash then leaves the old folder with everything off
		if err != nil {
			return true, err
		}
		res = moveRecordsResult{Reset: true, Folders: folders, RootOn: rootOn}
		if err := a.saveRemotePath(d.pair.Name, newPath); err != nil {
			return true, fmt.Errorf("%w. The folders were switched off and are checked again when you switch them on; nothing was deleted", err)
		}
		return true, b.useNewPath(d, newPath)
	})
	if err != nil {
		b.afterCloudChange(d)
		return api.Pair{}, err
	}
	done() // the re-checks below are new checks and must be allowed
	b.afterCloudChange(d)
	b.queueRechecks(d, res)
	return b.pair(d), nil
}
