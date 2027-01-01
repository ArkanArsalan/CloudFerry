package units

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/trash"
)

// Engine implements engine.Engine over an inner engine.
type Engine struct {
	inner engine.Engine
	// HomeCheck re-checks a home folder (D-046) before every run and returns
	// its resolved path. Without it, home folder units are not run.
	HomeCheck func(pairWorkDir, name string) (string, error)
	// Lister, if set, lets a full run switch on new one-sided folders (D-046 (c)).
	Lister DirLister
	// HomeDir is the user's home folder. autoNew leaves a new one-sided folder
	// alone when a visible top-level folder of that name exists there, so the
	// user can still switch it on as a home folder.
	HomeDir string
	// OnLinkFailed is told of a first link the engine started by itself (a new
	// folder in the cloud) that failed, so it can be logged. Optional.
	OnLinkFailed func(workDir, folder string, err *LinkError)
}

var _ engine.Engine = (*Engine)(nil)

// New wraps inner.
func New(inner engine.Engine) *Engine { return &Engine{inner: inner} }

// autoNew switches on the new folders that exist on one side only (D-046
// (c)): a trivially safe first link, as nothing is on the other side. Nothing
// is done when anything about it is unexpected (the folder then stays "new"
// and asks the user). Full runs only; the caller holds the pair lock. The
// result holds the reason to stop for each folder the cloud has twice.
func (e *Engine) autoNew(ctx context.Context, req engine.Request, st *State, lister DirLister) (twins map[string]string) {
	pr := engine.LinkRequest{Local: req.Local, Dest: req.Dest, WorkDir: req.WorkDir, TrashRoot: req.TrashRoot, FiltersFile: req.FiltersFile, KeepBoth: req.KeepBoth}
	m := &Manager{Inner: e.inner, Lister: lister, HomeCheck: e.HomeCheck}
	_, fl, err := m.List(ctx, pr)
	if err != nil {
		return nil
	}
	twins = map[string]string{}
	for _, f := range fl {
		if f.Twin != "" {
			twins[f.Name] = f.Twin
			continue
		}
		if f.State != "new" || (f.Where != "local" && f.Where != "cloud") || ctx.Err() != nil {
			continue
		}
		if e.homeHas(f.Name) {
			continue
		}
		pv, err := m.SwitchOnPreview(ctx, pr, f.Name)
		if err != nil || len(pv.Differ) > 0 || len(pv.Replaced) > 0 ||
			(f.Where == "local" && len(pv.OnlyRemote) > 0) || (f.Where == "cloud" && len(pv.OnlyLocal) > 0) {
			continue
		}
		_, _ = m.SwitchOnApply(ctx, pr, f.Name, pv.Token)
	}
	if ns, err := (Store{req.WorkDir}).Load(); err == nil {
		*st = ns
	}
	return twins
}

// homeHas reports whether HomeDir holds a visible folder (not a symlink) called name.
func (e *Engine) homeHas(name string) bool {
	if e.HomeDir == "" || strings.HasPrefix(name, ".") {
		return false
	}
	if isMount(filepath.Join(e.HomeDir, name)) {
		return true // not looked at; counts as present so nothing is switched on
	}
	fi, err := os.Lstat(filepath.Join(e.HomeDir, name))
	return err == nil && fi.IsDir()
}

func (e *Engine) RepairSupported(ctx context.Context) bool    { return e.inner.RepairSupported(ctx) }
func (e *Engine) Version(ctx context.Context) (string, error) { return e.inner.Version(ctx) }
func (e *Engine) ConfigFile(ctx context.Context) (string, error) {
	return e.inner.ConfigFile(ctx)
}

// errUnitsLink is returned for a whole-pair link in units mode; folders are
// linked one at a time by Manager (folders.go).
var errUnitsLink = errors.New("this pair syncs folder by folder; link folders one at a time")

func (e *Engine) PreviewLink(ctx context.Context, req engine.LinkRequest) (engine.Preview, error) {
	if st, err := (Store{req.WorkDir}).Load(); err != nil {
		return engine.Preview{}, fmt.Errorf("%w: %v", engine.ErrCannotRun, err)
	} else if st.Mode == ModeUnits {
		return engine.Preview{}, fmt.Errorf("%w: %v", engine.ErrCannotRun, errUnitsLink)
	}
	return e.inner.PreviewLink(ctx, req)
}

func (e *Engine) ApplyLink(ctx context.Context, req engine.LinkRequest, p engine.Preview) (engine.Result, error) {
	if st, err := (Store{req.WorkDir}).Load(); err != nil {
		return engine.Result{}, fmt.Errorf("%w: %v", engine.ErrCannotRun, err)
	} else if st.Mode == ModeUnits {
		return engine.Result{}, fmt.Errorf("%w: %v", engine.ErrCannotRun, errUnitsLink)
	}
	return e.inner.ApplyLink(ctx, req, p)
}

// RepairListings repairs the units whose last outcome was NeedsRepair. In
// whole mode it is a pass-through.
func (e *Engine) RepairListings(pairWorkDir string) error {
	st, err := (Store{pairWorkDir}).Load()
	if err != nil {
		return err
	}
	if st.Mode != ModeUnits {
		return e.inner.RepairListings(pairWorkDir)
	}
	all := append([]Unit{st.Root}, st.sortedOn()...)
	for _, u := range all {
		if o, ok := u.lastOutcome(); ok && o == engine.NeedsRepair {
			if err := e.inner.RepairListings(unitWorkDir(pairWorkDir, u.ID)); err != nil {
				return fmt.Errorf("%s: %w", unitLabel(u), err)
			}
		}
	}
	return nil
}

func unitWorkDir(pairWorkDir, id string) string { return filepath.Join(pairWorkDir, "units", id) }

func unitLabel(u Unit) string {
	if u.Folder == "" {
		return "the files in the top folder"
	}
	return "folder " + u.Folder
}

// joinDest appends folder to a Dest: "remote:path", "remote:" or an absolute path.
func joinDest(dest, folder string) string {
	if filepath.IsAbs(dest) {
		return filepath.Join(dest, folder)
	}
	if strings.HasSuffix(dest, ":") {
		return dest + folder
	}
	return strings.TrimRight(dest, "/") + "/" + folder
}

// unitFiltersPath is the unit's filters file, in a directory next to the pair's.
func unitFiltersPath(pairFilters, id string) string {
	base := strings.TrimSuffix(filepath.Base(pairFilters), filepath.Ext(pairFilters))
	return filepath.Join(filepath.Dir(pairFilters), base+".units", id+".txt")
}

func writeIfChanged(p string, content []byte) error {
	if old, err := os.ReadFile(p); err == nil && string(old) == string(content) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return writeFileAtomic(p, content)
}

// Sync runs one sync. Whole mode passes req through untouched.
func (e *Engine) Sync(ctx context.Context, req engine.Request) (engine.Result, error) {
	store := Store{req.WorkDir}
	st, err := store.Load()
	if err != nil {
		return engine.Result{}, fmt.Errorf("%w: %v", engine.ErrCannotRun, err)
	}
	if st.Mode != ModeUnits {
		return e.inner.Sync(ctx, req)
	}
	pairFilters, err := os.ReadFile(req.FiltersFile)
	if err != nil {
		return engine.Result{}, fmt.Errorf("%w: %v", engine.ErrCannotRun, err)
	}
	if req.Dest == "" || !filepath.IsAbs(req.Local) || req.WorkDir == "" || req.TrashRoot == "" {
		return engine.Result{}, fmt.Errorf("%w: units: Local, Dest, WorkDir and TrashRoot are required", engine.ErrCannotRun)
	}
	lister := e.Lister
	var apart map[string]string // folders spelled apart, by folded name
	if engine.CaseBlind {
		if lister == nil {
			return engine.Result{}, fmt.Errorf("%w: units: no cloud lister", engine.ErrCannotRun)
		}
		names, err := lister.ListDirs(ctx, req.Dest)
		if err != nil {
			return listFailed(err), ctx.Err()
		}
		tops, err := localTops(req.Local, st)
		if err != nil {
			return engine.Result{}, err
		}
		apart = caseClashes(names, tops, syncedFolders(st)...)
		lister = listedOnce{lister, req.Dest, names}
	}
	var twins map[string]string // folders the cloud has twice, when this run lists it
	if lister != nil && len(req.Only) == 0 && !req.ForceDeletes {
		if st.HomeMode {
			twins = e.autoNewHome(ctx, req, &st, lister, apart)
		} else {
			twins = e.autoNew(ctx, req, &st, lister)
		}
	}
	// Prepare every filters file before any unit runs, so a rule that cannot
	// be translated stops the whole run before anything moves.
	files := map[string][]byte{}
	rootRuns := !st.HomeMode || (st.Root.On && st.Root.Linked) // home mode: the files in ~ only when switched on (D-048)
	if rootRuns {
		files[unitFiltersPath(req.FiltersFile, RootID)] = rootFiltersFor(st, pairFilters)
	}
	folders := st.sortedOn()
	for _, u := range folders {
		b, err := folderFilters(pairFilters, u.Folder)
		if err != nil {
			return engine.Result{}, fmt.Errorf("%w: %v", engine.ErrCannotRun, err)
		}
		files[unitFiltersPath(req.FiltersFile, u.ID)] = b
	}
	for p, b := range files {
		if err := rewriteFilters(p, b); err != nil {
			return engine.Result{}, err
		}
	}

	// Only (D-041): a targeted run covers just these units. A forced run
	// (I4) is always a full cycle, whatever the caller asked. The inner
	// engine never sees Only.
	var only map[string]bool
	if len(req.Only) > 0 && !req.ForceDeletes {
		only = make(map[string]bool, len(req.Only))
		for _, n := range req.Only {
			only[n] = true
		}
	}
	req.Only = nil
	m := merger{targeted: only != nil}
	run := func(u *Unit, ur engine.Request) (stop bool, err error) {
		label := unitLabel(*u)
		last, hadLast := u.lastOutcome()
		// I4: the force flag goes only to a unit the guard blocked last time.
		ur.ForceDeletes = req.ForceDeletes && hadLast && last == engine.DeleteGuard
		// A unit the guard, an access check or two equal names stopped is
		// skipped by automatic runs: it would only trip again. A user-started
		// run retries it, still guarded unless the force rule above applies.
		// Nothing about the unit changes while it is skipped.
		if hadLast && isBlockedOutcome(last) && !u.Recheck && !req.UserStarted && !req.ForceDeletes {
			why := u.LastMessage
			if why == "" {
				why = "stopped earlier; press Sync now to try again"
			}
			m.add(u.Folder, label, engine.Result{Outcome: last, Message: why})
			return false, nil
		}
		var res engine.Result
		u.Recheck = false
		if why := apart[engine.FoldName(engine.DiskName(u.Folder))]; why != "" && u.Folder != "" {
			res = engine.Result{Outcome: engine.DuplicateNames, ExitCode: -1, Message: why + engine.CarriesOn, Recheck: true}
			m.add(u.Folder, label, res)
			u.LastOutcome, u.LastMessage, u.Recheck = res.Outcome.String(), res.Message, true
			return false, store.Save(st)
		}
		// The run of one of two folders of a name cannot see the other, and
		// rclone may work in either.
		if why := twins[u.Folder]; why != "" {
			res = engine.Result{Outcome: engine.DuplicateNames, ExitCode: -1, Message: why}
			m.add(u.Folder, label, res)
			u.LastOutcome, u.LastMessage = res.Outcome.String(), res.Message
			return false, store.Save(st)
		}
		if u.Home != "" || (st.HomeMode && u.Folder == "") { // D-046: the path checks run before every run
			if why := e.checkHomeUnit(req, st, *u, pairFilters); why != "" {
				res = engine.Result{Outcome: engine.AccessCheckFailed, ExitCode: -1, Message: why}
				m.add(u.Folder, label, res)
				u.LastOutcome, u.LastMessage = res.Outcome.String(), res.Message
				return false, store.Save(st)
			}
		}
		if u.Folder != "" {
			if fi, serr := os.Stat(ur.Local); serr != nil || !fi.IsDir() {
				res = engine.Result{Outcome: engine.AccessCheckFailed, ExitCode: -1,
					Message: fmt.Sprintf("folder %s is missing on this computer; switch it off or restore it", u.Folder)}
				m.add(u.Folder, label, res)
				u.LastOutcome, u.LastMessage = res.Outcome.String(), res.Message
				return false, store.Save(st)
			}
		}
		res, err = e.inner.Sync(ctx, ur)
		if u.Folder != "" {
			if terr := adoptTrash(req.TrashRoot, ur.TrashRoot, u.Folder, u.Home, &res); terr != nil {
				res.Errors = append(res.Errors, terr.Error())
			}
		}
		if err != nil {
			m.add(u.Folder, label, res)
			return true, fmt.Errorf("%s: %w", label, err)
		}
		if res.Outcome == engine.AccessCheckFailed && u.Folder != "" {
			res.Message = fmt.Sprintf("folder %s is missing on this computer or in the cloud (its marker file was not found); switch it off or restore it", u.Folder)
		}
		m.add(u.Folder, label, res)
		u.LastOutcome, u.LastMessage, u.Recheck = res.Outcome.String(), "", res.Recheck
		if isBlockedOutcome(res.Outcome) {
			u.LastMessage = res.Message
		}
		if serr := store.Save(st); serr != nil {
			return true, serr
		}
		return res.Outcome == engine.AuthRequired || res.Outcome == engine.Offline || res.Outcome == engine.KeyUnavailable || res.Outcome == engine.KeyMissing, nil
	}

	// Root first (unless a targeted run does not touch it, or in home mode it is off).
	if only != nil && !only[""] {
		m.listBlocked(st.Root)
		return e.runFolders(ctx, req, &st, folders, only, run, &m)
	}
	if !rootRuns {
		return e.runFolders(ctx, req, &st, folders, only, run, &m)
	}
	rr := req
	rr.WorkDir = unitWorkDir(req.WorkDir, RootID)
	rr.FiltersFile = unitFiltersPath(req.FiltersFile, RootID)
	rr.TopLevelOnly = st.HomeMode
	stop, err := run(&st.Root, rr)
	if err != nil || stop {
		return m.result(), err
	}
	return e.runFolders(ctx, req, &st, folders, only, run, &m)
}

// checkHomeUnit is the check of a home folder, or of the files directly in the
// home folder, before it runs. It returns why it must not run, "" if it may.
func (e *Engine) checkHomeUnit(req engine.Request, st State, u Unit, pairFilters []byte) string {
	want, what := u.Home, "home folder "+u.Folder
	if u.Folder == "" { // home mode root unit: the home folder itself
		want, what = req.Local, "the files in your home folder"
	}
	why := "" // a mount point is never looked at
	if u.Folder != "" && !isMount(want) {
		why = refusal(u.Folder, want)
	}
	real, err := "", errors.New("home folders are not supported by this daemon")
	switch {
	case why != "":
		err = errors.New(why)
	case e.HomeCheck != nil:
		real, err = e.HomeCheck(req.WorkDir, u.Folder)
	}
	if err == nil && !samePath(real, want) {
		err = fmt.Errorf("it now resolves to %s, not %s", real, want)
	}
	if err != nil {
		return fmt.Sprintf("%s is not safe to sync any more (%v); nothing was changed. Switch it off or fix it", what, err)
	}
	if u.Folder == "" {
		if err := checkRootFiles(want, rootFiltersFor(st, pairFilters)); err != nil {
			// An automatic run skips what stopped here: only a user's run looks again.
			return fmt.Sprintf("%v. Nothing was changed; press Sync now to try again", err)
		}
	}
	return ""
}

// samePath reports whether a and b name one folder: where capitals do not tell
// names apart, neither do they here.
func samePath(a, b string) bool {
	if engine.CaseBlind {
		return engine.FoldName(a) == engine.FoldName(b)
	}
	return a == b
}

// runFolders runs the folder units that are on and linked, by name, skipping
// those a targeted run (only != nil) does not name. sortedOn returns copies,
// so the outcome is written back to the state's own entry.
func (e *Engine) runFolders(ctx context.Context, req engine.Request, st *State, folders []Unit, only map[string]bool,
	run func(*Unit, engine.Request) (bool, error), m *merger) (engine.Result, error) {
	for _, f := range folders {
		if only != nil && !only[f.Folder] {
			m.listBlocked(f) // not run, but still reported while it waits for the user
			continue
		}
		if cerr := ctx.Err(); cerr != nil {
			return m.result(), cerr
		}
		ur := req
		ur.Local = f.localPath(req.Local)
		ur.Dest = joinDest(req.Dest, f.Folder)
		ur.WorkDir = unitWorkDir(req.WorkDir, f.ID)
		ur.FiltersFile = unitFiltersPath(req.FiltersFile, f.ID)
		ur.TrashRoot = filepath.Join(req.TrashRoot, ".units-"+f.ID)
		idx := indexOf(st.Units, f.Folder)
		stop, err := run(&st.Units[idx], ur)
		if err != nil || stop {
			return m.result(), err
		}
	}
	return m.result(), nil
}

func indexOf(us []Unit, folder string) int {
	for i := range us {
		if us[i].Folder == folder {
			return i
		}
	}
	return -1
}

// adoptTrash moves what a folder unit trashed into the pair's trash, so
// paths stay relative to the pair root. The unit's staging root holds run
// directories whose files are relative to the folder; each becomes a new run
// of the pair trash with the folder as its first path component:
//
//	<stage>/<run>/a.txt  ->  <pairTrash>/<new run>/<folder>/a.txt
//
// internal/trash then lists "Work/a.txt" and restores it into <local>/Work/.
// Staging lives inside the pair trash root (same file system, so a rename);
// internal/trash ignores it because its name is not a run id. A run that
// cannot be moved stays in the staging dir, and the error says where.
//
// A home folder unit (home != "") marks each new run (MarkHomeRun) so that a
// restore puts the file back into the home folder, not under the pair's
// local folder (D-046).
func adoptTrash(pairTrash, stage, folder, home string, res *engine.Result) error {
	ents, err := os.ReadDir(stage)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	tr := trash.Trash{Root: pairTrash}
	var errs []string
	for _, ent := range ents {
		if !ent.IsDir() {
			continue
		}
		src := filepath.Join(stage, ent.Name())
		if os.Remove(src) == nil { // empty run dir: nothing was trashed
			continue
		}
		id, err := tr.NewRun()
		if err == nil {
			dst := filepath.Join(pairTrash, id)
			if home != "" {
				err = MarkHomeRun(pairTrash, id, folder, home)
			}
			if err == nil {
				if err = os.Rename(src, filepath.Join(dst, folder)); err == nil {
					res.TrashDir = dst
					continue
				}
			}
			os.Remove(dst)
			_ = os.Remove(filepath.Join(pairTrash, homeRunsDir, id))
		}
		errs = append(errs, fmt.Sprintf("trashed files of folder %s are kept in %s: %v", folder, src, err))
	}
	os.Remove(stage) // only if empty
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// isBlockedOutcome: the unit needs the user, and nothing else is wrong with it.
func isBlockedOutcome(o engine.Outcome) bool {
	return o == engine.DeleteGuard || o == engine.AccessCheckFailed || o == engine.DuplicateNames
}

// merger collects unit results into one engine.Result.
type merger struct {
	res      engine.Result
	worst    engine.Outcome
	have     bool
	failed   []string
	stopped  bool
	targeted bool                 // a targeted run (Request.Only): units it does not name were not looked at
	okRuns   int                  // units that finished OK
	other    bool                 // a unit failed in a way that is not "blocked"
	blocked  []engine.BlockedUnit // units that are stopped until the user acts (run or skipped)
	needs    []string             // "folder X needs you: why", same order
}

// severity orders the outcomes by how much the user is needed (D-040).
func severity(o engine.Outcome) int {
	switch o {
	case engine.Fatal:
		return 9
	case engine.NeedsRelink:
		return 8
	case engine.NotLinked:
		return 7
	case engine.NeedsRepair:
		return 6
	case engine.AccessCheckFailed:
		return 5
	case engine.DeleteGuard:
		return 4
	case engine.Retryable:
		return 3
	case engine.LockHeld:
		return 2
	// Lowest: a same-name stop must not take over the pair's outcome, or a
	// passing failure elsewhere is never retried and a guard stop beside it
	// cannot be confirmed.
	case engine.DuplicateNames:
		return 1
	}
	return 0 // OK
}

func prefixAll(folder string, in []string) []string {
	if folder == "" {
		return in
	}
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = path.Join(folder, s)
		if s == "" {
			out[i] = folder
		}
	}
	return out
}

// listBlocked reports a unit a targeted run leaves out, if it waits for the
// user, so the pair keeps showing it. It does not touch the unit.
func (m *merger) listBlocked(u Unit) {
	if o, ok := u.lastOutcome(); ok && isBlockedOutcome(o) {
		why := u.LastMessage
		if why == "" {
			why = "stopped earlier; press Sync now to try again"
		}
		m.add(u.Folder, unitLabel(u), engine.Result{Outcome: o, Message: why, Recheck: u.Recheck})
	}
}

// add merges one unit's result. folder is "" for the root unit.
func (m *merger) add(folder, label string, r engine.Result) {
	t := &m.res
	t.Recheck = t.Recheck || r.Recheck
	t.Copied += r.Copied
	t.Deleted += r.Deleted
	t.Renamed += r.Renamed
	t.Duration += r.Duration
	t.Conflicts = append(t.Conflicts, prefixAll(folder, r.Conflicts)...)
	t.Skipped = append(t.Skipped, prefixAll(folder, r.Skipped)...)
	t.WouldDelete = append(t.WouldDelete, prefixAll(folder, r.WouldDelete)...)
	if len(t.WouldDelete) > 50 {
		t.WouldDelete = t.WouldDelete[:50]
	}
	t.Errors = append(t.Errors, prefixAll(folder, r.Errors)...)
	if room := engine.MaxErrorPaths - len(t.ErrorPaths); room > 0 {
		t.ErrorPaths = append(t.ErrorPaths, prefixAll(folder, r.ErrorPaths[:min(room, len(r.ErrorPaths))])...)
	}
	t.LocalRenamed = append(t.LocalRenamed, r.LocalRenamed...)
	for _, tr := range r.Transfers {
		if len(t.Transfers) >= engine.MaxTransfers {
			break
		}
		if folder != "" {
			tr.Path = path.Join(folder, tr.Path)
			if tr.Copy != "" {
				tr.Copy = path.Join(folder, tr.Copy)
			}
		}
		t.Transfers = append(t.Transfers, tr)
	}
	if r.TrashDir != "" {
		t.TrashDir = r.TrashDir
	}
	if r.Outcome == engine.AuthRequired || r.Outcome == engine.Offline || r.Outcome == engine.KeyUnavailable || r.Outcome == engine.KeyMissing {
		// The cloud is out of reach for every unit: this is the outcome.
		m.stopped = true
		t.Outcome, t.ExitCode, t.Message = r.Outcome, r.ExitCode, r.Message
		m.have = true
		return
	}
	switch {
	case r.Outcome == engine.OK:
		m.okRuns++
	case isBlockedOutcome(r.Outcome):
		m.blocked = append(m.blocked, engine.BlockedUnit{Folder: folder, Outcome: r.Outcome, Reason: r.Message})
		m.needs = append(m.needs, label+" needs you: "+r.Message)
	default:
		m.other = true
	}
	if r.Outcome != engine.OK {
		why := r.Message
		if why == "" {
			why = r.Outcome.String()
		}
		sep := ": "
		if r.Outcome == engine.DuplicateNames { // it often shows beside another folder's outcome
			sep = " needs you: "
		}
		m.failed = append(m.failed, label+sep+why)
	}
	if !m.have || severity(r.Outcome) > severity(m.worst) {
		m.worst = r.Outcome
		t.ExitCode = r.ExitCode
	}
	m.have = true
}

func (m *merger) result() engine.Result {
	t := m.res
	if m.stopped {
		return t
	}
	t.Outcome = m.worst
	if len(m.failed) > 0 {
		t.Message = strings.Join(m.failed, "; ")
	}
	// Some units finished OK and the rest only wait for the user: the pair as
	// a whole is not blocked. If no unit ran OK in a full cycle there is
	// nothing to keep syncing, and the plain worst outcome (a blocked pair)
	// stays. A targeted run only looked at some units: it never blocks the pair.
	if !m.other && len(m.blocked) > 0 && (m.okRuns > 0 || m.targeted) {
		t.Outcome, t.Blocked = engine.PartlyBlocked, m.blocked
		t.Message = strings.Join(m.needs, "; ")
	}
	return t
}
