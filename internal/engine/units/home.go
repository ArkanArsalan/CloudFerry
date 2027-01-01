package units

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// Home folders (D-046): a top-level, non-hidden folder of the user's home
// (for example ~/Documents) syncs two-way, in place, with <remote>/<name>. It
// is a folder unit whose local path is the home folder itself. Switching on
// is the same preview-then-apply first link as for any folder; switching off
// is SwitchOff, which never removes a home folder.

// IsMount, if set, reports whether a path is a mount point. It must answer
// from the mount table alone (no system call on the path): home folders that
// are mount points (rclone or network mounts) are refused without being
// touched, as a hung mount would block the daemon. An unreadable table must
// answer true (fail closed).
var IsMount func(path string) bool

// mountReason is why a mounted top-level entry cannot be switched on.
const mountReason = "a mounted drive or network folder; CloudFerry does not sync it"

func isMount(path string) bool { return IsMount != nil && IsMount(path) }

// HomeFolder is one candidate as ListHome shows it.
type HomeFolder struct {
	Name    string
	Where   string // "local", "cloud" or "both"; home mode only (D-048)
	State   string // "on" or "off"
	Reason  string // why an "off" folder cannot be switched on now, "" if it can
	Note    string // a soft hint; the folder can still be switched on (home mode)
	Outcome string // outcome of the unit's last sync, "" if none
}

// ListHome lists the direct, non-hidden folders of the home folder (symlinks
// are not listed) with their state. It changes nothing.
func (m *Manager) ListHome(pr engine.LinkRequest) (mode string, out []HomeFolder, err error) {
	if err := needPaths(pr); err != nil {
		return "", nil, err
	}
	if m.HomeDir == "" {
		return "", nil, fmt.Errorf("%w: units: no home folder known", engine.ErrCannotRun)
	}
	st, err := Store{pr.WorkDir}.Load()
	if err != nil {
		return "", nil, err
	}
	ents, err := os.ReadDir(m.HomeDir)
	if err != nil {
		return "", nil, err
	}
	for _, e := range ents {
		n := e.Name()
		if !e.Type().IsDir() || strings.HasPrefix(n, ".") || checkFolder(n) != nil {
			continue
		}
		hf := HomeFolder{Name: n, State: "off"}
		i := indexOf(st.Units, n)
		on := i >= 0 && st.Units[i].On && st.Units[i].Home != ""
		if hidden(e) && !on { // one that is on stays listed, so that it can be switched off
			continue
		}
		if on {
			hf.State, hf.Outcome = "on", st.Units[i].LastOutcome
			hf.Note = leftOutNote(pr.FiltersFile, st.Units[i].ID)
		} else if _, err := m.homeJob(context.Background(), pr, n, true, false); err != nil {
			hf.Reason = err.Error()
		}
		out = append(out, hf)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return st.Mode, out, nil
}

// homeJob validates a home folder switch-on and prepares the link request
// (filters file, fresh work dir). With dry it only validates. With create (the
// preview) and a pair in home mode, a folder that exists only in the cloud
// gets an empty ~/<name>, which the marker and the downloads need (D-048).
func (m *Manager) homeJob(ctx context.Context, pr engine.LinkRequest, name string, dry, create bool) (engine.LinkRequest, error) {
	if err := needPaths(pr); err != nil {
		return engine.LinkRequest{}, err
	}
	if err := checkFolder(name); err != nil {
		return engine.LinkRequest{}, refuse("%v", err)
	}
	if strings.HasPrefix(name, ".") {
		return engine.LinkRequest{}, refuse("%s is a hidden folder; only visible folders of your home folder can be switched on", name)
	}
	if m.HomeDir != "" {
		p := filepath.Join(m.HomeDir, name)
		if isMount(p) {
			return engine.LinkRequest{}, refuse("%s", mountReason)
		}
		if why := refusal(name, p); why != "" {
			return engine.LinkRequest{}, refuse("%s", why)
		}
	}
	st, err := Store{pr.WorkDir}.Load()
	if err != nil {
		return engine.LinkRequest{}, err
	}
	if st.Mode != ModeUnits {
		return engine.LinkRequest{}, refuse("this pair syncs as a whole: enable folder mode first (\"cloudferry folders enable <pair>\"), then switch the home folder on. Nothing was migrated")
	}
	if i := indexOf(st.Units, name); i >= 0 && st.Units[i].On {
		if st.Units[i].Home != "" {
			return engine.LinkRequest{}, refuse("home folder %s is already switched on", name)
		}
		return engine.LinkRequest{}, refuse("%s in the cloud is already synced as a normal folder inside %s; switch that folder off first if you want to sync %s instead", name, pr.Local, HomeName(name))
	}
	pairFilters, err := os.ReadFile(pr.FiltersFile)
	if err != nil {
		return engine.LinkRequest{}, err
	}
	if ignoreMatcher(pairFilters)(name) {
		return engine.LinkRequest{}, refuse("folder %s matches an ignore pattern of this pair, so it is not synced", name)
	}
	if m.HomeCheck == nil {
		return engine.LinkRequest{}, refuse("this daemon cannot check home folders")
	}
	if st.HomeMode && !dry && m.HomeDir != "" {
		if _, lerr := os.Lstat(filepath.Join(m.HomeDir, name)); errors.Is(lerr, fs.ErrNotExist) {
			cloud, _, cerr := m.cloudDirs(ctx, pr.Dest, ignoreMatcher(pairFilters))
			switch {
			case cerr != nil:
				return engine.LinkRequest{}, fmt.Errorf("cannot list the folders in the cloud: %w", cerr)
			case !cloud[name]:
				return engine.LinkRequest{}, refuse("there is no folder %s in your home folder or in the cloud", name)
			case !create:
				return engine.LinkRequest{}, refuse("folder %s does not exist on this computer yet; preview it first", name)
			}
			if err := m.refuseTwinPath(ctx, joinDest(pr.Dest, name)); err != nil {
				return engine.LinkRequest{}, err
			}
			if err := os.Mkdir(filepath.Join(m.HomeDir, name), 0o755); err != nil {
				return engine.LinkRequest{}, err
			}
		}
	}
	real, err := m.HomeCheck(pr.WorkDir, name)
	if err != nil {
		return engine.LinkRequest{}, refuse("%v", err)
	}
	id := FolderID(name)
	req := engine.LinkRequest{Local: real, Dest: joinDest(pr.Dest, name), TrashRoot: filepath.Join(pr.TrashRoot, ".units-"+id),
		WorkDir: unitWorkDir(pr.WorkDir, id), FiltersFile: unitFiltersPath(pr.FiltersFile, id), Quick: pr.Quick, OnCheck: pr.OnCheck, KeepBoth: pr.KeepBoth}
	if dry {
		return req, nil
	}
	if err := m.refuseOtherSpelling(ctx, pr.Dest, m.HomeDir, name); err != nil {
		return engine.LinkRequest{}, err
	}
	b, err := folderFilters(pairFilters, name)
	if err != nil {
		return engine.LinkRequest{}, refuse("%v", err)
	}
	if err := writeIfChanged(req.FiltersFile, b); err != nil {
		return engine.LinkRequest{}, err
	}
	if _, err := moveAside(req.WorkDir, "old", stamp()); err != nil { // D-040 (3): always a fresh first link
		return engine.LinkRequest{}, err
	}
	return req, nil
}

// HomePreview is the read-only first step of switching a home folder on. It
// adds the markers on both sides and compares them, like SwitchOnPreview.
func (m *Manager) HomePreview(ctx context.Context, pr engine.LinkRequest, name string) (engine.Preview, error) {
	existed := true // a mount point is never looked at (homeJob refuses it)
	if !isMount(filepath.Join(m.HomeDir, name)) {
		_, lerr := os.Lstat(filepath.Join(m.HomeDir, name))
		existed = lerr == nil || !errors.Is(lerr, fs.ErrNotExist)
	}
	req, err := m.homeJob(ctx, pr, name, false, true)
	if err != nil {
		if !existed {
			removeCreated(m.HomeDir, name)
		}
		return engine.Preview{}, err
	}
	pv, err := m.Inner.PreviewLink(ctx, req)
	if err != nil && !existed {
		removeCreated(m.HomeDir, name)
	}
	return pv, err
}

// AbandonCheck removes the empty ~/<name> that a check made for a folder that
// exists only in the cloud (see removeCreated); the caller knows it did not
// exist before the check.
func (m *Manager) AbandonCheck(name string) { removeCreated(m.HomeDir, name) }

// removeCreated removes ~/<name>, which the preview made for a folder that
// exists only in the cloud, when it holds nothing but our own marker file. It
// is os.Remove only: a folder with anything else in it stays.
func removeCreated(home, name string) {
	if home == "" || checkFolder(name) != nil {
		return
	}
	dir := filepath.Join(home, name)
	ents, err := os.ReadDir(dir)
	if err != nil || len(ents) > 1 || len(ents) == 1 && ents[0].Name() != ".cloudferry-marker" {
		return
	}
	if len(ents) == 1 {
		if os.Remove(filepath.Join(dir, ents[0].Name())) != nil {
			return
		}
	}
	_ = os.Remove(dir)
}

// HomeApply performs the fresh first link of a previewed home folder (the
// token is the preview's) and records it as on. Nothing is deleted: differing
// files keep both versions (D-030).
func (m *Manager) HomeApply(ctx context.Context, pr engine.LinkRequest, name, token string) (engine.Result, error) {
	req, err := m.homeJob(ctx, pr, name, false, false)
	if err != nil {
		return engine.Result{}, err
	}
	req.OnProgress = m.LinkProgress
	return m.applyUnit(ctx, pr, req, name, token, req.Local)
}

// HomeRoot is the state of the files directly in the home folder (home mode).
type HomeRoot struct {
	On      bool
	Count   int   // visible files directly in the home folder
	Size    int64 // their size in bytes
	Outcome string
}

// HomeList is what ListHomeMode shows.
type HomeList struct {
	Folders []HomeFolder
	Root    HomeRoot
}

// ListHomeMode lists, for a pair in home mode (D-048), every visible top-level
// folder of the home folder plus the folders that exist only in the cloud, and
// the state of the files directly in the home folder. It changes nothing. An
// unreachable cloud is not an error: the cloud-only folders are then missing.
func (m *Manager) ListHomeMode(ctx context.Context, pr engine.LinkRequest) (HomeList, error) {
	var out HomeList
	if err := needPaths(pr); err != nil {
		return out, err
	}
	if m.HomeDir == "" {
		return out, fmt.Errorf("%w: units: no home folder known", engine.ErrCannotRun)
	}
	st, err := Store{pr.WorkDir}.Load()
	if err != nil {
		return out, err
	}
	if !st.HomeMode {
		return out, refuse("this pair is not in home mode")
	}
	filters, err := os.ReadFile(pr.FiltersFile)
	if err != nil {
		return out, err
	}
	ignored := ignoreMatcher(filters)
	ents, err := os.ReadDir(m.HomeDir)
	if err != nil {
		return out, err
	}
	local := map[string]bool{}
	for _, e := range ents {
		n := e.Name()
		switch {
		case strings.HasPrefix(n, ".") || ignored(n) || hidden(e):
		case e.Type().IsDir() && checkFolder(n) == nil:
			local[n] = true
		case e.Type().IsRegular():
			if fi, err := e.Info(); err == nil {
				out.Root.Count++
				out.Root.Size += fi.Size()
			}
		}
	}
	out.Root.On, out.Root.Outcome = st.Root.On && st.Root.Linked, st.Root.LastOutcome
	cloud, _, cerr := m.cloudDirs(ctx, pr.Dest, func(n string) bool { return ignored(n) || strings.HasPrefix(n, ".") })
	if errors.Is(cerr, engine.ErrAuth) || errors.Is(cerr, engine.ErrKeyLocked) {
		return out, cerr // the user has to act: do not show an empty cloud
	}
	if cerr != nil {
		cloud = nil
	}
	seen := map[string]bool{}
	for _, n := range st.Seen {
		seen[n] = true
	}
	names := map[string]bool{}
	for n := range local {
		names[n] = true
	}
	for n := range cloud {
		names[n] = true
	}
	for _, u := range st.Units {
		if u.On && u.Home != "" {
			names[u.Folder] = true
		}
	}
	var apart map[string]string
	if engine.CaseBlind {
		apart = caseClashes(slices.Collect(maps.Keys(cloud)), slices.Collect(maps.Keys(local)), syncedFolders(st)...)
	}
	for n := range names {
		hf := HomeFolder{Name: n, State: "off"}
		switch {
		case local[n] && cloud[n]:
			hf.Where = "both"
		case cloud[n]:
			hf.Where = "cloud"
			if contains(st.Held, n) {
				hf.Note = "new in the cloud: switch it on to download"
			}
		default:
			hf.Where = "local"
		}
		if i := indexOf(st.Units, n); i >= 0 && st.Units[i].On && st.Units[i].Home != "" {
			hf.State, hf.Outcome = "on", st.Units[i].LastOutcome
			hf.Note = leftOutNote(pr.FiltersFile, st.Units[i].ID)
		} else if hf.Where != "cloud" {
			if _, err := m.homeJob(ctx, pr, n, true, false); err != nil {
				hf.Reason = err.Error()
			} else if hf.Where == "both" && (contains(st.Held, n) || st.Baselined && !seen[n]) {
				hf.Note = "A folder with this name already exists in the cloud. Switching it on checks both sides first; nothing starts until you press Start."
			}
		} else if p := filepath.Join(m.HomeDir, n); !isMount(p) {
			if why := refusal(n, p); why != "" {
				hf.Reason, hf.Note = why, ""
			}
		}
		if why := apart[engine.FoldName(engine.DiskName(n))]; why != "" && hf.State == "off" {
			hf.Reason, hf.Note = why+engine.ThenTryAgain, ""
		}
		out.Folders = append(out.Folders, hf)
	}
	sort.Slice(out.Folders, func(i, j int) bool { return out.Folders[i].Name < out.Folders[j].Name })
	return out, nil
}

// rootJob validates switching the files directly in the home folder on and
// prepares the link request (the home mode root filters, a fresh work dir).
func (m *Manager) rootJob(pr engine.LinkRequest) (engine.LinkRequest, error) {
	if err := needPaths(pr); err != nil {
		return engine.LinkRequest{}, err
	}
	st, err := Store{pr.WorkDir}.Load()
	if err != nil {
		return engine.LinkRequest{}, err
	}
	if !st.HomeMode {
		return engine.LinkRequest{}, refuse("this pair is not in home mode")
	}
	if st.Root.On {
		return engine.LinkRequest{}, refuse("the files in your home folder are already switched on")
	}
	if m.HomeCheck == nil {
		return engine.LinkRequest{}, refuse("this daemon cannot check the home folder")
	}
	real, err := m.HomeCheck(pr.WorkDir, "")
	if err != nil {
		return engine.LinkRequest{}, refuse("%v", err)
	}
	if real != pr.Local {
		return engine.LinkRequest{}, refuse("your home folder now resolves to %s, not %s", real, pr.Local)
	}
	pairFilters, err := os.ReadFile(pr.FiltersFile)
	if err != nil {
		return engine.LinkRequest{}, err
	}
	filters := homeRootFilters(pairFilters)
	if err := checkRootFiles(real, filters); err != nil {
		return engine.LinkRequest{}, refuse("%v", err)
	}
	req := unitReq(pr, "")
	req.TopLevelOnly = true
	req.Quick, req.OnCheck = pr.Quick, pr.OnCheck
	if err := writeIfChanged(req.FiltersFile, filters); err != nil {
		return engine.LinkRequest{}, err
	}
	if _, err := moveAside(req.WorkDir, "old", stamp()); err != nil { // D-040 (3): always a fresh first link
		return engine.LinkRequest{}, err
	}
	return req, nil
}

// RootPreview is the read-only first step of syncing the files directly in the
// home folder with the files directly in the cloud folder: markers on both
// sides and a comparison of the top-level files only.
func (m *Manager) RootPreview(ctx context.Context, pr engine.LinkRequest) (engine.Preview, error) {
	req, err := m.rootJob(pr)
	if err != nil {
		return engine.Preview{}, err
	}
	return m.Inner.PreviewLink(ctx, req)
}

// RootApply performs the fresh first link of the previewed root unit (the
// token is the preview's) and records it as on. Nothing is deleted: differing
// files keep both versions (D-030).
func (m *Manager) RootApply(ctx context.Context, pr engine.LinkRequest, token string) (engine.Result, error) {
	req, err := m.rootJob(pr)
	if err != nil {
		return engine.Result{}, err
	}
	req.OnProgress = m.LinkProgress
	res, err := m.Inner.ApplyLink(ctx, req, engine.Preview{Token: token})
	if err != nil || res.Outcome != engine.OK {
		return res, linkFailed("the files in your home folder", res, err)
	}
	store := Store{pr.WorkDir}
	st, err := store.Load()
	if err != nil {
		return res, err
	}
	st.Root = Unit{ID: RootID, On: true, Linked: true}
	if err := store.Save(st); err != nil {
		return res, fmt.Errorf("the link worked but its state could not be saved: %w. Switching on again is safe", err)
	}
	return res, nil
}

// RootOff stops syncing the files directly in the home folder. No file on
// either side is touched; the unit's old sync state is moved aside.
func (m *Manager) RootOff(pr engine.LinkRequest) (OffResult, error) {
	var out OffResult
	if err := needPaths(pr); err != nil {
		return out, err
	}
	store := Store{pr.WorkDir}
	st, err := store.Load()
	if err != nil {
		return out, err
	}
	if !st.HomeMode || !st.Root.On {
		return out, refuse("the files in your home folder are not switched on")
	}
	last, _ := st.Root.lastOutcome()
	st.Root = Unit{ID: RootID}
	if err := store.Save(st); err != nil {
		return out, err
	}
	if _, err := moveAside(unitWorkDir(pr.WorkDir, RootID), "old", stamp()); err != nil {
		out.Warning = fmt.Sprintf("the old sync state could not be moved aside (%v); it is moved aside when the files are switched on again", err)
	}
	if last == engine.DeleteGuard {
		out.GuardCleared = true
		for _, u := range st.sortedOn() {
			if o, ok := u.lastOutcome(); ok && o == engine.DeleteGuard {
				out.GuardCleared = false
			}
		}
	}
	return out, nil
}

// autoNewHome is autoNew for a pair in home mode (D-048 d). The first time it
// can look at the cloud it only records which folders exist (Seen), so
// nothing that was there before the user chose is created. After that, a
// folder in the cloud that is not in Seen, not switched on and not in the home
// folder yet is created there and switched on through the usual preview and
// first link, if that shows nothing to upload or compare. A folder with that
// name already in the home folder stays off (the user decides); a folder made
// in the home folder is never switched on here. Full runs only. The result
// holds the reason to stop for each folder the cloud has twice. apart holds the
// folders spelled apart (see caseClashes).
func (e *Engine) autoNewHome(ctx context.Context, req engine.Request, st *State, lister DirLister, apart map[string]string) (twins map[string]string) {
	if e.HomeDir == "" {
		return nil
	}
	pr := engine.LinkRequest{Local: req.Local, Dest: req.Dest, WorkDir: req.WorkDir, TrashRoot: req.TrashRoot, FiltersFile: req.FiltersFile, KeepBoth: req.KeepBoth}
	m := &Manager{Inner: e.inner, Lister: lister, HomeCheck: e.HomeCheck, HomeDir: e.HomeDir}
	filters, err := os.ReadFile(req.FiltersFile)
	if err != nil {
		return nil
	}
	cloud, twins, err := m.cloudDirs(ctx, req.Dest, func(n string) bool { return ignoreMatcher(filters)(n) || strings.HasPrefix(n, ".") })
	if err != nil {
		return nil
	}
	store := Store{req.WorkDir}
	if !st.Baselined {
		st.Baselined, st.Seen = true, sortedNames(cloud)
		_ = store.Save(*st)
		return twins
	}
	// Every look records everything it sees, so only a folder that appeared
	// after the previous look is new, and a folder the user switched off (or
	// removed) is never "new" again.
	seen := map[string]bool{}
	for _, n := range st.Seen {
		seen[n] = true
	}
	var fresh []string
	for _, n := range sortedNames(cloud) {
		if !seen[n] {
			fresh = append(fresh, n)
		}
	}
	known := sortedNames(cloud)
	for _, u := range st.Units {
		known = append(known, u.Folder)
	}
	changed := addSeen(st, known...)
	hold := func(n string) {
		if !contains(st.Held, n) {
			st.Held, changed = sortedNames(setOf(append(st.Held, n))), true
		}
	}
	if len(fresh) > maxAutoNew { // a glitchy listing, or a big change: nothing is switched on by itself
		for _, n := range fresh {
			hold(n)
		}
		fresh = nil
	}
	for _, n := range fresh {
		if p := filepath.Join(e.HomeDir, n); twins[n] != "" || apart[engine.FoldName(engine.DiskName(n))] != "" || isMount(p) || refusal(n, p) != "" {
			hold(n)
			continue
		}
		if _, err := os.Lstat(filepath.Join(e.HomeDir, n)); err == nil || !errors.Is(err, fs.ErrNotExist) {
			hold(n) // something of that name is there: the user decides
		}
	}
	if changed {
		_ = store.Save(*st)
	}
	for _, n := range fresh {
		if ctx.Err() != nil || contains(st.Held, n) || indexOf(st.Units, n) >= 0 && st.Units[indexOf(st.Units, n)].On {
			continue
		}
		pv, err := m.HomePreview(ctx, pr, n)
		if err != nil {
			continue // HomePreview has removed what it made
		}
		if len(pv.Differ) > 0 || len(pv.Replaced) > 0 || len(pv.OnlyLocal) > 0 {
			removeCreated(e.HomeDir, n) // backing off: the folder was made for this preview
			continue
		}
		if _, err := m.HomeApply(ctx, pr, n, pv.Token); err != nil && e.OnLinkFailed != nil {
			var le *LinkError
			if errors.As(err, &le) {
				e.OnLinkFailed(req.WorkDir, n, le)
			}
		}
	}
	if ns, err := store.Load(); err == nil {
		*st = ns
	}
	return twins
}

// maxAutoNew is how many new cloud folders one look may switch on by itself.
const maxAutoNew = 3

// addSeen adds names to st.Seen (sorted, no duplicates) and reports whether it changed.
func addSeen(st *State, names ...string) bool {
	set := map[string]bool{}
	for _, n := range st.Seen {
		set[n] = true
	}
	changed := false
	for _, n := range names {
		if !set[n] {
			set[n], changed = true, true
		}
	}
	if changed {
		st.Seen = sortedNames(set)
	}
	return changed
}

func contains(l []string, n string) bool {
	for _, x := range l {
		if x == n {
			return true
		}
	}
	return false
}

func setOf(l []string) map[string]bool {
	m := make(map[string]bool, len(l))
	for _, x := range l {
		m[x] = true
	}
	return m
}

func sortedNames(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
