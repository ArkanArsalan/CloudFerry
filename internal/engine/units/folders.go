package units

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/trash"
)

// The folder-toggle flows of FR-39 (D-040). Every method here is started by
// the user (invariant I1) and the caller runs it while no sync can run for the
// pair (I5). Old work dirs are moved aside, never deleted, and never reused.

// DirLister lists the top-level folders of a cloud destination.
type DirLister interface {
	ListDirs(ctx context.Context, dest string) ([]string, error)
}

// twinFinder is a DirLister that knows whether its cloud can hold two folders
// of one name (Google Drive). Both answers are the reason to stop, "" if there
// is none or the cloud cannot hold two.
type twinFinder interface {
	TwinName(dest, name string) string
	TwinPath(ctx context.Context, dest string) (string, error)
}

// Manager runs the folder-toggle flows. Inner does the links (the rclone
// runner), Lister reads the cloud side.
type Manager struct {
	Inner  engine.Engine
	Lister DirLister
	// HomeDir and HomeCheck serve the home folders (home.go, D-046).
	// HomeCheck does every path check and returns the resolved path.
	HomeDir   string
	HomeCheck func(pairWorkDir, name string) (string, error)
	// LinkProgress, if set, gets the progress of a home folder's first link.
	LinkProgress func(engine.Progress)
}

// Refusal is an error that was refused for a reason the user can act on. Its
// text is ready to show; the pair is unchanged (apart from marker files).
type Refusal string

func (r Refusal) Error() string { return string(r) }

// errHomeModePair is the refusal of the generic folder operations on a home mode pair.
const errHomeModePair = "this pair syncs your home folder; use home-folders"

func refuse(format string, a ...any) error { return Refusal(fmt.Sprintf(format, a...)) }

// Folder is one top-level folder as List shows it.
type Folder struct {
	Name    string
	ID      string
	Where   string // "local", "cloud", "both" or "none" (only in the state)
	State   string // "on", "off", "new", "missing"
	Reason  string
	Outcome string // outcome of the unit's last sync, "" if none
	Home    bool   // a home folder (D-046): synced in place from the user's home
	Twin    string // why it cannot be synced: the cloud has it twice, "" if not
}

func needPaths(pr engine.LinkRequest) error {
	if pr.Dest == "" || !filepath.IsAbs(pr.Local) || !filepath.IsAbs(pr.WorkDir) || !filepath.IsAbs(pr.TrashRoot) || !filepath.IsAbs(pr.FiltersFile) {
		return fmt.Errorf("%w: units: Local, Dest, WorkDir, TrashRoot and FiltersFile are required", engine.ErrCannotRun)
	}
	return nil
}

// ignoreMatcher reports whether the pair's ignore patterns (the "- pattern"
// lines of its filters file) match a top-level folder name.
func ignoreMatcher(filters []byte) func(string) bool {
	// The "{{...}}" lines at the start are the shortcuts of Windows, by name.
	shortcuts := engine.ShortcutRuleNames(filters)
	var pats []string
	for _, line := range strings.Split(string(engine.SetShortcutRules(filters, nil)), "\n") {
		p, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "- ")
		if !ok || p == "" || strings.HasSuffix(p, "/**") {
			continue
		}
		p = strings.TrimPrefix(p, "/")
		if strings.Contains(p, "/") {
			continue
		}
		pats = append(pats, p)
	}
	return func(name string) bool {
		if slices.ContainsFunc(shortcuts, func(s string) bool { return strings.EqualFold(s, name) }) {
			return true
		}
		for _, p := range pats {
			if ok, _ := path.Match(p, name); ok {
				return true
			}
		}
		return false
	}
}

// localDirs lists the real top-level folders of local (symlinks are not
// folders here) that are not ignored.
func localDirs(local string, ignored func(string) bool) (map[string]bool, error) {
	ents, err := os.ReadDir(local)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, e := range ents {
		if e.Type().IsDir() && !ignored(e.Name()) && checkFolder(e.Name()) == nil {
			out[e.Name()] = true
		}
	}
	return out, nil
}

// cloudDirs lists the top-level folders of dest that are not ignored. twins
// holds the reason to stop for each one that is there twice.
func (m *Manager) cloudDirs(ctx context.Context, dest string, ignored func(string) bool) (dirs map[string]bool, twins map[string]string, err error) {
	if m.Lister == nil {
		return nil, nil, errors.New("units: no cloud lister")
	}
	names, err := m.Lister.ListDirs(ctx, dest)
	if err != nil {
		return nil, nil, err
	}
	finder, _ := m.Lister.(twinFinder)
	dirs, twins = map[string]bool{}, map[string]string{}
	for _, n := range names {
		if ignored(n) || checkFolder(n) != nil {
			continue
		}
		if dirs[n] && finder != nil {
			if why := finder.TwinName(dest, n); why != "" {
				twins[n] = why
			}
		}
		dirs[n] = true
	}
	return dirs, twins, nil
}

// refuseTwinPath refuses a cloud destination of which any part exists twice.
func (m *Manager) refuseTwinPath(ctx context.Context, dest string) error {
	finder, ok := m.Lister.(twinFinder)
	if !ok {
		return nil
	}
	why, err := finder.TwinPath(ctx, dest)
	if err != nil {
		return fmt.Errorf("cannot list the folders in the cloud: %w", err)
	}
	if why != "" {
		return refuse("%s", why)
	}
	return nil
}

// mergeOtherSpellings gives each folder that is on the other capitals its name
// has on this computer or in the cloud: they are the same folder, not a new one.
func mergeOtherSpellings(st State, names, local, cloud map[string]bool) {
	if st.Mode != ModeUnits {
		return
	}
	for _, u := range st.Units {
		if !u.On {
			continue
		}
		for n := range names {
			if n != u.Folder && engine.FoldName(n) == engine.FoldName(u.Folder) {
				local[u.Folder] = local[u.Folder] || local[n]
				cloud[u.Folder] = cloud[u.Folder] || cloud[n]
				delete(names, n)
			}
		}
	}
}

// refuseOtherSpelling refuses to switch folder on when the cloud or dir spells
// it in other capitals: it would be a second unit of one folder (D-080 b).
func (m *Manager) refuseOtherSpelling(ctx context.Context, dest, dir, folder string) error {
	if !engine.CaseBlind {
		return nil
	}
	if m.Lister == nil {
		return errors.New("units: no cloud lister")
	}
	cloud, err := m.Lister.ListDirs(ctx, dest)
	if err != nil {
		return fmt.Errorf("cannot list the folders in the cloud: %w", err)
	}
	cloud = slices.DeleteFunc(slices.Clone(cloud), func(n string) bool { return engine.FoldName(n) != engine.FoldName(folder) })
	local, err := dirNames(dir, folder)
	if err != nil {
		return err
	}
	if why := caseClashes(cloud, local)[engine.FoldName(engine.DiskName(folder))]; why != "" {
		return refuse("%s", why+engine.ThenTryAgain)
	}
	for _, n := range slices.Concat(local, cloud) {
		if n != folder {
			return refuse("the folder %q is spelled %q on this computer and in the cloud: switch %q on instead", folder, n, n)
		}
	}
	return nil
}

// List returns the pair's mode and its top-level folders, from both sides.
// It changes nothing. In whole mode every folder is "on".
func (m *Manager) List(ctx context.Context, pr engine.LinkRequest) (mode string, folders []Folder, err error) {
	if err := needPaths(pr); err != nil {
		return "", nil, err
	}
	st, err := Store{pr.WorkDir}.Load()
	if err != nil {
		return "", nil, err
	}
	filters, err := os.ReadFile(pr.FiltersFile)
	if err != nil {
		return "", nil, err
	}
	ignored := ignoreMatcher(filters)
	local, err := localDirs(pr.Local, ignored)
	if err != nil {
		return "", nil, err
	}
	cloud, twins, err := m.cloudDirs(ctx, pr.Dest, ignored)
	if err != nil {
		return "", nil, fmt.Errorf("cannot list the folders in the cloud: %w", err)
	}
	known := map[string]Unit{}
	names := map[string]bool{}
	for n := range local {
		names[n] = true
	}
	for n := range cloud {
		names[n] = true
	}
	if st.Mode == ModeUnits {
		for _, u := range st.Units {
			known[u.Folder] = u
			names[u.Folder] = true
		}
	}
	var apart map[string]string
	if engine.CaseBlind {
		home, err := localTops(pr.Local, st)
		if err != nil {
			return "", nil, err
		}
		apart = caseClashes(slices.Collect(maps.Keys(cloud)), slices.Concat(slices.Collect(maps.Keys(local)), home), syncedFolders(st)...)
		mergeOtherSpellings(st, names, local, cloud)
	}
	for n := range names {
		f := Folder{Name: n, ID: FolderID(n), Twin: twins[n]}
		if why := apart[engine.FoldName(engine.DiskName(n))]; why != "" {
			f.Twin = why + engine.ThenTryAgain
			if known[n].On { // its runs look again
				f.Twin = why + engine.CarriesOn
			}
		}
		l := local[n]
		if hu, ok := known[n]; ok && hu.Home != "" {
			f.Home = true
			fi, serr := os.Lstat(hu.Home)
			l = serr == nil && fi.IsDir()
		}
		switch c := cloud[n]; {
		case l && c:
			f.Where = "both"
		case l:
			f.Where = "local"
		case c:
			f.Where = "cloud"
		default:
			f.Where = "none"
		}
		u, inState := known[n]
		switch {
		case st.Mode != ModeUnits:
			f.State = "on"
		case !inState:
			f.State, f.Reason = "new", "new folder: it is not synced until you switch it on"
		case !u.On:
			f.State = "off"
		case !l:
			f.State, f.Reason, f.Outcome = "missing", "the folder is missing on this computer; switch it off or restore it", u.LastOutcome
		case !cloud[n]:
			f.State, f.Reason, f.Outcome = "missing", "the folder is missing in the cloud; switch it off or restore it", u.LastOutcome
		default:
			f.State, f.Outcome = "on", u.LastOutcome
		}
		folders = append(folders, f)
	}
	sort.Slice(folders, func(i, j int) bool { return folders[i].Name < folders[j].Name })
	return st.Mode, folders, nil
}

// FiltersFile is the filters file of the unit of a folder, next to the pair's.
func FiltersFile(pairFilters, folder string) string {
	return unitFiltersPath(pairFilters, FolderID(folder))
}

// unitReq is the link request of one unit. folder is "" for the root unit.
func unitReq(pr engine.LinkRequest, folder string) engine.LinkRequest {
	if folder == "" {
		return engine.LinkRequest{Local: pr.Local, Dest: pr.Dest, TrashRoot: pr.TrashRoot,
			WorkDir: unitWorkDir(pr.WorkDir, RootID), FiltersFile: unitFiltersPath(pr.FiltersFile, RootID), KeepBoth: pr.KeepBoth}
	}
	id := FolderID(folder)
	return engine.LinkRequest{Local: filepath.Join(pr.Local, folder), Dest: joinDest(pr.Dest, folder),
		TrashRoot: filepath.Join(pr.TrashRoot, ".units-"+id),
		WorkDir:   unitWorkDir(pr.WorkDir, id), FiltersFile: unitFiltersPath(pr.FiltersFile, id), KeepBoth: pr.KeepBoth}
}

func stamp() string { return time.Now().UTC().Format("20060102T150405.000000000Z") }

// moveAside renames p to p.<tag>-<stamp> (a free name). A missing p is fine.
// Nothing is deleted; ids never contain ".", so the new name cannot be a unit's.
func moveAside(p, tag, ts string) (string, error) {
	if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	for n := 1; n < 1000; n++ {
		dst := p + "." + tag + "-" + ts
		if n > 1 {
			dst += fmt.Sprintf("-%d", n)
		}
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		return dst, os.Rename(p, dst)
	}
	return "", fmt.Errorf("units: no free name to move %s aside", p)
}

// moveWholeAside moves the whole-pair engine state (the files of the pair work
// dir; the units directory stays) into <work>/whole-old-<ts>. It returns that
// directory, or "" when there was nothing to move.
func moveWholeAside(workDir, ts string) (string, error) {
	ents, err := os.ReadDir(workDir)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(workDir, "whole-old-"+ts)
	made := false
	for _, e := range ents {
		if !e.Type().IsRegular() {
			continue
		}
		if !made {
			if err := os.Mkdir(dir, 0o700); err != nil {
				return "", err
			}
			made = true
		}
		if err := os.Rename(filepath.Join(workDir, e.Name()), filepath.Join(dir, e.Name())); err != nil {
			return dir, err
		}
	}
	if !made {
		return "", nil
	}
	return dir, nil
}

func listSome(l []string) string {
	const max = 5
	if len(l) > max {
		return strings.Join(l[:max], ", ") + fmt.Sprintf(" and %d more", len(l)-max)
	}
	return strings.Join(l, ", ")
}

// differences describes what a preview would still change, "" if nothing.
func differences(pv engine.Preview) string {
	var parts []string
	if n := len(pv.OnlyLocal); n > 0 {
		parts = append(parts, fmt.Sprintf("%d only on this computer (%s)", n, listSome(pv.OnlyLocal)))
	}
	if n := len(pv.OnlyRemote); n > 0 {
		parts = append(parts, fmt.Sprintf("%d only in the cloud (%s)", n, listSome(pv.OnlyRemote)))
	}
	if all := append(append([]string{}, pv.Differ...), replacedPaths(pv)...); len(all) > 0 {
		parts = append(parts, fmt.Sprintf("%d with different content (%s)", len(all), listSome(all)))
	}
	return strings.Join(parts, "; ")
}

// replacedPaths are the files of a preview that the newer version would replace (D-051).
func replacedPaths(pv engine.Preview) []string {
	out := make([]string, 0, len(pv.Replaced))
	for _, r := range pv.Replaced {
		out = append(out, r.Path)
	}
	return out
}

// LinkError is a failed first link (an error or an outcome other than OK). It
// carries the engine's result, so the daemon can log what rclone said.
type LinkError struct {
	Label  string
	Result engine.Result
	Err    error
	msg    string
}

func (e *LinkError) Error() string { return e.msg }
func (e *LinkError) Unwrap() error { return e.Err }

// LogFile is where rclone's log of the failed link was kept, or "".
func (e *LinkError) LogFile() string {
	if e.Result.LinkStateKept == "" || len(e.Result.Log) == 0 {
		return ""
	}
	return filepath.Join(e.Result.LinkStateKept, engine.FailedLogName)
}

// linkFailed turns a failed ApplyLink into an error that says what is safe
// and what rclone said. The error is a *LinkError, except for a stale preview.
func linkFailed(label string, res engine.Result, err error) error {
	if errors.Is(err, engine.ErrPreviewStale) {
		return refuse("%s: the files changed since the preview, or the preview was not the last one; preview again. Nothing was changed", label)
	}
	le := &LinkError{Label: label, Result: res, Err: err}
	why := res.Reason()
	if why != "" {
		why = "; rclone said: " + why
	}
	if err != nil {
		le.msg = fmt.Sprintf("%s: the link failed: %v%s. No file was deleted", label, err, why)
	} else {
		msg := fmt.Sprintf("%s: the link failed (%s", label, res.Outcome)
		// After a stop for two equal names the first sync may have moved files
		// to the trash, and the reason is CloudFerry's own: it is said once.
		twin := res.Outcome == engine.DuplicateNames
		if twin {
			why = ""
		}
		switch {
		case res.Outcome == engine.NeedsRepair:
			// rclone's "must run --resync" is no advice for a link, which is a resync.
			msg += ": rclone stopped with an error during the first sync; trying again starts fresh"
		case res.Message != "":
			msg += ": " + res.Message
		}
		msg += why
		if len(res.LocalRenamed) > 0 {
			msg += "; these local files were already renamed and are intact: " + strings.Join(res.LocalRenamed, ", ")
		}
		if f := le.LogFile(); f != "" {
			msg += "; rclone's log is in " + f
		}
		le.msg = msg + ")"
		if !twin {
			le.msg += ". No file was deleted"
		}
	}
	return le
}

// EnableResult is what EnableFolders did.
type EnableResult struct {
	Linked    []string // folders that are on now (the top folder's files are always synced)
	Off       []string // folders left off
	WholeKept string   // where the whole-pair engine state was moved to
}

// EnableFolders turns a linked whole-mode pair into folder mode: every folder
// except those in off becomes a unit. syncWhole runs one normal, not forced,
// whole-pair sync; its error refuses the migration (D-040 (4)). Each unit's
// first link is a PreviewLink (which creates the markers on both sides) and
// must show nothing to copy or rename; only then are the links applied, and
// only after all of them worked is the state saved and the whole-pair engine
// state moved aside. Any failure before that leaves the pair in whole mode
// exactly as it was; unit work dirs of an earlier failed attempt are moved
// aside, never reused.
func (m *Manager) EnableFolders(ctx context.Context, pr engine.LinkRequest, off []string, syncWhole func(context.Context) error) (EnableResult, error) {
	var out EnableResult
	if err := needPaths(pr); err != nil {
		return out, err
	}
	st, err := Store{pr.WorkDir}.Load()
	if err != nil {
		return out, err
	}
	if st.HomeMode { // D-048: a home mode pair has its own switches
		return out, refuse(errHomeModePair)
	}
	if st.Mode == ModeUnits {
		return out, refuse("this pair already syncs folder by folder")
	}
	for _, o := range off {
		if err := checkFolder(o); err != nil {
			return out, refuse("%v", err)
		}
	}
	if err := syncWhole(ctx); err != nil {
		return out, err
	}
	pairFilters, err := os.ReadFile(pr.FiltersFile)
	if err != nil {
		return out, err
	}
	ignored := ignoreMatcher(pairFilters)
	local, err := localDirs(pr.Local, ignored)
	if err != nil {
		return out, err
	}
	cloud, twins, err := m.cloudDirs(ctx, pr.Dest, ignored)
	if err != nil {
		return out, fmt.Errorf("cannot list the folders in the cloud: %w", err)
	}
	all := map[string]bool{}
	for n := range local {
		all[n] = true
	}
	for n := range cloud {
		all[n] = true
	}
	offSet := map[string]bool{}
	for _, o := range off {
		if !all[o] {
			return out, refuse("%q is not a folder of this pair (folders: %s)", o, sortedKeys(all))
		}
		offSet[o] = true
	}
	var onNames []string
	for n := range all {
		if offSet[n] {
			out.Off = append(out.Off, n)
		} else {
			onNames = append(onNames, n)
		}
	}
	sort.Strings(onNames)
	sort.Strings(out.Off)
	// Refuse before any marker is written.
	if err := m.refuseTwinPath(ctx, pr.Dest); err != nil {
		return out, err
	}
	for _, n := range onNames {
		if why := twins[n]; why != "" {
			return out, refuse("%s", why)
		}
	}

	type job struct {
		folder string
		req    engine.LinkRequest
		prev   engine.Preview
	}
	jobs := []*job{{folder: "", req: unitReq(pr, "")}}
	filters := map[string][]byte{jobs[0].req.FiltersFile: rootFilters(pairFilters)}
	for _, n := range onNames {
		j := &job{folder: n, req: unitReq(pr, n)}
		b, err := folderFilters(pairFilters, n)
		if err != nil {
			return out, refuse("%v", err)
		}
		jobs, filters[j.req.FiltersFile] = append(jobs, j), b
	}
	label := func(j *job) string { return unitLabel(Unit{Folder: j.folder}) }
	for p, b := range filters {
		if err := writeIfChanged(p, b); err != nil {
			return out, err
		}
	}
	ts := stamp()
	for _, j := range jobs { // never reuse what an earlier attempt left
		if _, err := moveAside(j.req.WorkDir, "old", ts); err != nil {
			return out, err
		}
	}
	for _, j := range jobs {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		pv, err := m.Inner.PreviewLink(ctx, j.req)
		if err != nil {
			return out, fmt.Errorf("%s: cannot compare both sides: %w. The pair still syncs as a whole; nothing was changed except marker files", label(j), err)
		}
		if d := differences(pv); d != "" {
			return out, refuse("%s differs between this computer and the cloud: %s. Let the pair sync first, or resolve it, then try again. The pair still syncs as a whole; nothing was changed except marker files", label(j), d)
		}
		j.prev = pv
	}
	for _, j := range jobs {
		res, err := m.Inner.ApplyLink(ctx, j.req, j.prev) // user-started: the enable request
		if err != nil || res.Outcome != engine.OK {
			if j.folder != "" { // the root unit's trash is the pair's own
				adoptAfterDuplicate(pr.TrashRoot, j.req.TrashRoot, j.folder, "", &res)
			}
			return out, fmt.Errorf("%w. The pair still syncs as a whole", linkFailed(label(j), res, err))
		}
		if j.folder != "" {
			_ = adoptTrash(pr.TrashRoot, j.req.TrashRoot, j.folder, "", &res)
		}
	}
	ns := State{Mode: ModeUnits, Root: Unit{ID: RootID, On: true, Linked: true}}
	for _, n := range onNames {
		ns.Units = append(ns.Units, Unit{Folder: n, ID: FolderID(n), On: true, Linked: true})
		out.Linked = append(out.Linked, n)
	}
	for _, n := range out.Off {
		ns.Units = append(ns.Units, Unit{Folder: n, ID: FolderID(n)})
	}
	if err := (Store{pr.WorkDir}).Save(ns); err != nil {
		return out, fmt.Errorf("the folders were linked but the state could not be saved: %w. The pair still syncs as a whole; enabling again is safe", err)
	}
	// The state is saved: the whole-pair engine state is no longer used. If
	// it cannot be moved, it only stays where it is, unused.
	out.WholeKept, _ = moveWholeAside(pr.WorkDir, ts)
	return out, nil
}

func sortedKeys(m map[string]bool) string {
	var l []string
	for k := range m {
		l = append(l, k)
	}
	sort.Strings(l)
	return strings.Join(l, ", ")
}

// switchOnJob validates a switch-on and prepares what the link needs: the
// unit's filters file, a fresh work dir and, for a folder that exists only in
// the cloud, an empty local folder (the marker needs a place). create is true
// for the preview.
func (m *Manager) switchOnJob(ctx context.Context, pr engine.LinkRequest, folder string, create bool) (engine.LinkRequest, error) {
	if err := needPaths(pr); err != nil {
		return engine.LinkRequest{}, err
	}
	if err := checkFolder(folder); err != nil {
		return engine.LinkRequest{}, refuse("%v", err)
	}
	st, err := Store{pr.WorkDir}.Load()
	if err != nil {
		return engine.LinkRequest{}, err
	}
	if st.HomeMode { // the generic switch makes a unit without the per-run home checks (D-048)
		return engine.LinkRequest{}, refuse(errHomeModePair)
	}
	if st.Mode != ModeUnits {
		return engine.LinkRequest{}, refuse("this pair syncs as a whole; enable folder mode first")
	}
	if i := indexOf(st.Units, folder); i >= 0 && st.Units[i].On {
		return engine.LinkRequest{}, refuse("folder %s is already switched on", folder)
	}
	pairFilters, err := os.ReadFile(pr.FiltersFile)
	if err != nil {
		return engine.LinkRequest{}, err
	}
	ignored := ignoreMatcher(pairFilters)
	if ignored(folder) {
		return engine.LinkRequest{}, refuse("folder %s matches an ignore pattern of this pair, so it is not synced", folder)
	}
	if i := indexOf(st.Units, folder); i >= 0 && st.Units[i].Home != "" && st.Units[i].On {
		return engine.LinkRequest{}, refuse("folder %s is already switched on as a home folder", folder)
	}
	req := unitReq(pr, folder)
	if engine.CaseBlind {
		if i := slices.IndexFunc(st.Units, func(u Unit) bool { return u.On && engine.FoldName(u.Folder) == engine.FoldName(folder) }); i >= 0 {
			return engine.LinkRequest{}, refuse("folder %s is already switched on as %s", folder, st.Units[i].Folder)
		}
	}
	if err := m.refuseOtherSpelling(ctx, pr.Dest, pr.Local, folder); err != nil {
		return engine.LinkRequest{}, err
	}
	fi, err := os.Lstat(req.Local)
	switch {
	case err == nil && !fi.IsDir():
		return engine.LinkRequest{}, refuse("%s on this computer is not a folder", req.Local)
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return engine.LinkRequest{}, err
	case err != nil: // only in the cloud, if at all
		cloud, _, cerr := m.cloudDirs(ctx, pr.Dest, ignored)
		if cerr != nil {
			return engine.LinkRequest{}, fmt.Errorf("cannot list the folders in the cloud: %w", cerr)
		}
		if !cloud[folder] {
			return engine.LinkRequest{}, refuse("there is no folder %s on this computer or in the cloud", folder)
		}
		if create {
			if err := m.refuseTwinPath(ctx, req.Dest); err != nil {
				return engine.LinkRequest{}, err
			}
			if err := os.Mkdir(req.Local, 0o755); err != nil {
				return engine.LinkRequest{}, err
			}
		} else {
			return engine.LinkRequest{}, refuse("folder %s does not exist on this computer yet; preview it first", folder)
		}
	}
	b, err := folderFilters(pairFilters, folder)
	if err != nil {
		return engine.LinkRequest{}, refuse("%v", err)
	}
	if err := writeIfChanged(req.FiltersFile, b); err != nil {
		return engine.LinkRequest{}, err
	}
	// D-040 (3): a switch-on is always a fresh first link; the old work dir
	// (stale listings would replay old deletes into the cloud) is kept aside.
	if _, err := moveAside(req.WorkDir, "old", stamp()); err != nil {
		return engine.LinkRequest{}, err
	}
	return req, nil
}

// SwitchOnPreview is the read-only first step of switching a folder on (a
// folder that is off or new, in the cloud, on this computer or both). It adds
// the markers on both sides and, for a cloud-only folder, creates the empty
// local folder.
func (m *Manager) SwitchOnPreview(ctx context.Context, pr engine.LinkRequest, folder string) (engine.Preview, error) {
	req, err := m.switchOnJob(ctx, pr, folder, true)
	if err != nil {
		return engine.Preview{}, err
	}
	return m.Inner.PreviewLink(ctx, req)
}

// SwitchOnApply performs the fresh first link of a previewed folder (the
// token is the preview's) and records the folder as on. It deletes nothing:
// differing files keep both versions (D-030).
func (m *Manager) SwitchOnApply(ctx context.Context, pr engine.LinkRequest, folder, token string) (engine.Result, error) {
	req, err := m.switchOnJob(ctx, pr, folder, false)
	if err != nil {
		return engine.Result{}, err
	}
	return m.applyUnit(ctx, pr, req, folder, token, "")
}

// applyUnit links one unit and records it as on. home is "" or the resolved
// home folder path.
func (m *Manager) applyUnit(ctx context.Context, pr, req engine.LinkRequest, folder, token, home string) (engine.Result, error) {
	res, err := m.Inner.ApplyLink(ctx, req, engine.Preview{Token: token}) // user-started: the switch-on request
	label := unitLabel(Unit{Folder: folder})
	if err != nil || res.Outcome != engine.OK {
		adoptAfterDuplicate(pr.TrashRoot, req.TrashRoot, folder, home, &res)
		return res, linkFailed(label, res, err)
	}
	_ = adoptTrash(pr.TrashRoot, req.TrashRoot, folder, home, &res)
	store := Store{pr.WorkDir}
	st, err := store.Load()
	if err != nil {
		return res, err
	}
	u := Unit{Folder: folder, ID: FolderID(folder), Home: home, On: true, Linked: true}
	if i := indexOf(st.Units, folder); i >= 0 {
		st.Units[i] = u
	} else {
		st.Units = append(st.Units, u)
	}
	if st.HomeMode {
		addSeen(&st, folder) // a folder the user chose is never "new from another device" later
		st.Held = sortedNames(setOf(removeName(st.Held, folder)))
	}
	if err := store.Save(st); err != nil {
		return res, fmt.Errorf("the link worked but its state could not be saved: %w. Switching the folder on again is safe", err)
	}
	return res, nil
}

// adoptAfterDuplicate puts into the pair trash what a first link that ended on
// two equal names moved away: that sync ran to its end. A failure to do so
// becomes part of the reason.
func adoptAfterDuplicate(pairTrash, stage, folder, home string, res *engine.Result) {
	if res.Outcome != engine.DuplicateNames {
		return
	}
	if err := adoptTrash(pairTrash, stage, folder, home, res); err != nil {
		res.Message = strings.TrimSuffix(res.Message, ".") + ". " + err.Error()
	}
}

// OffResult is what SwitchOff did.
type OffResult struct {
	RemovedLocal bool   // the local folder was moved into the trash
	TrashRun     string // the trash run holding it
	GuardCleared bool   // the folder was blocked by the delete guard and no unit is any more
	Warning      string // something minor that did not work
}

// SwitchOff stops syncing a folder: it is marked off and its work dir moved
// aside. The cloud is never touched. With removeLocal the local folder is
// moved, in one rename, into the pair trash as a new run (so "trash restore"
// sees it as <folder>/...); if that rename is not possible nothing at all is
// changed.
func (m *Manager) SwitchOff(pr engine.LinkRequest, folder string, removeLocal bool) (OffResult, error) {
	var out OffResult
	if err := needPaths(pr); err != nil {
		return out, err
	}
	store := Store{pr.WorkDir}
	st, err := store.Load()
	if err != nil {
		return out, err
	}
	if st.Mode != ModeUnits {
		return out, refuse("this pair syncs as a whole; there are no folders to switch off")
	}
	i := indexOf(st.Units, folder)
	if i < 0 || !st.Units[i].On {
		return out, refuse("folder %q is not switched on", folder)
	}
	if removeLocal && (st.HomeMode || st.Units[i].Home != "") {
		return out, refuse("folder %s is a home folder: CloudFerry never removes it from your computer. Switch it off without removing it", folder)
	}
	localDir := filepath.Join(pr.Local, folder)
	haveLocal := false
	if removeLocal {
		fi, err := os.Lstat(localDir)
		switch {
		case err == nil && !fi.IsDir():
			return out, refuse("%s is not a plain folder; nothing was removed", localDir)
		case err == nil:
			haveLocal = true
		case !errors.Is(err, fs.ErrNotExist):
			return out, err
		}
	}
	prev := st.Units[i]
	last, _ := prev.lastOutcome()
	st.Units[i].On, st.Units[i].Linked, st.Units[i].LastOutcome, st.Units[i].Home = false, false, "", ""
	if err := store.Save(st); err != nil {
		return out, err
	}
	if haveLocal {
		run, err := moveToTrash(pr.TrashRoot, localDir, folder)
		if err != nil {
			st.Units[i] = prev
			if serr := store.Save(st); serr != nil {
				return out, fmt.Errorf("%w (the folder is off now, because its state could not be put back: %v)", err, serr)
			}
			return out, err
		}
		out.RemovedLocal, out.TrashRun = true, run
	}
	if _, err := moveAside(unitWorkDir(pr.WorkDir, prev.ID), "old", stamp()); err != nil {
		out.Warning = fmt.Sprintf("the old sync state of the folder could not be moved aside (%v); it is moved aside when the folder is switched on again", err)
	}
	if last == engine.DeleteGuard {
		out.GuardCleared = true
		for _, u := range append([]Unit{st.Root}, st.sortedOn()...) {
			if o, ok := u.lastOutcome(); ok && o == engine.DeleteGuard {
				out.GuardCleared = false
			}
		}
	}
	return out, nil
}

// moveToTrash renames the local folder into a new run of the pair trash.
func moveToTrash(trashRoot, localDir, folder string) (run string, err error) {
	tr := trash.Trash{Root: trashRoot}
	id, err := tr.NewRun()
	if err != nil {
		return "", fmt.Errorf("cannot create a trash run: %w. Nothing was changed", err)
	}
	runDir := filepath.Join(trashRoot, id)
	if err := os.Rename(localDir, filepath.Join(runDir, folder)); err != nil {
		os.Remove(runDir) // empty
		return "", refuse("cannot move %s into the trash in one step (the trash may be on another file system): %v. Nothing was removed or changed; the folder stays where it is", localDir, err)
	}
	return id, nil
}

func removeName(l []string, n string) []string {
	var out []string
	for _, x := range l {
		if x != n {
			out = append(out, x)
		}
	}
	return out
}
