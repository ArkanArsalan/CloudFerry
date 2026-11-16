package units

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// DisableResult is what DisableFolders did.
type DisableResult struct {
	Included  []string // off or new folders that are part of the whole sync now
	UnitsKept string   // where the folder-mode state and work dirs were moved to
}

// offFolders returns the folders that are not synced in units mode (off, or
// new and not decided yet) and so may differ between the two sides. A folder
// that exists nowhere is not listed.
func offFolders(fs []Folder) (off []string) {
	for _, f := range fs {
		if (f.State == "off" || f.State == "new") && f.Where != "none" {
			off = append(off, f.Name)
		}
	}
	return off
}

func orNoneList(l []string) string {
	if len(l) == 0 {
		return "none"
	}
	return strings.Join(l, ", ")
}

// disablePlan checks (a) and (c): no unit is blocked, and include names every
// folder that is not synced, and only those. It changes nothing.
func (m *Manager) disablePlan(ctx context.Context, pr engine.LinkRequest, include []string) error {
	st, err := Store{pr.WorkDir}.Load()
	if err != nil {
		return err
	}
	if st.HomeMode {
		return refuse(errHomeModePair)
	}
	if st.Mode != ModeUnits {
		return refuse("this pair already syncs as a whole")
	}
	for _, u := range append([]Unit{st.Root}, st.sortedOn()...) {
		if o, ok := u.lastOutcome(); ok && o == engine.DeleteGuard {
			return refuse("%s is stopped by the delete guard; resolve that first (confirm the deletes, or switch the folder off). Folder mode was not changed", unitLabel(u))
		}
	}
	_, fs, err := m.List(ctx, pr)
	if err != nil {
		return err
	}
	for _, f := range fs {
		if f.State == "missing" {
			return refuse("folder %s is missing on one side; switch it off or restore it first. Folder mode was not changed", f.Name)
		}
	}
	off := offFolders(fs)
	named := map[string]bool{}
	for _, n := range include {
		if err := checkFolder(n); err != nil {
			return refuse("%v", err)
		}
		if !slices.Contains(off, n) {
			return refuse("%q is not an off or new folder of this pair (those are: %s)", n, orNoneList(off))
		}
		named[n] = true
	}
	var unnamed []string
	for _, n := range off {
		if !named[n] {
			unnamed = append(unnamed, n)
		}
	}
	if len(unnamed) > 0 {
		return refuse("these folders are not synced now, so they may differ between this computer and the cloud: %s. Say that they become part of the whole sync (include_off); "+
			"they are compared first and both versions of files that differ are kept; nothing is deleted. Folder mode was not changed", strings.Join(unnamed, ", "))
	}
	return nil
}

// DisableFolders turns a units-mode pair back into a whole pair (the reverse
// of EnableFolders). syncFolders runs one normal, not forced, folder-mode sync
// and must end OK. Every folder that is off or new must be named in include;
// these are compared on both sides by the whole-pair first link, which renames
// differing local files and keeps both versions. The whole preview may show
// nothing except differences inside the named folders; only then is the link
// applied, and only after it worked is the units directory (state and unit
// work dirs) moved to <work>/units-old-<ts>, never deleted. Any failure before
// that leaves folder mode as it was. Folder markers stay; they exist on both
// sides, so the whole-pair access check finds each one.
func (m *Manager) DisableFolders(ctx context.Context, pr engine.LinkRequest, include []string, syncFolders func(context.Context) error) (DisableResult, error) {
	var out DisableResult
	if err := needPaths(pr); err != nil {
		return out, err
	}
	if err := m.disablePlan(ctx, pr, include); err != nil {
		return out, err
	}
	if err := syncFolders(ctx); err != nil {
		return out, err
	}
	// The sync may have changed what is blocked or off; check again.
	if err := m.disablePlan(ctx, pr, include); err != nil {
		return out, err
	}
	pv, err := m.Inner.PreviewLink(ctx, pr)
	if err != nil {
		return out, fmt.Errorf("cannot compare both sides: %w. Folder mode was not changed (only marker files may have been added)", err)
	}
	var stray []string
	for _, l := range [][]string{pv.OnlyLocal, pv.OnlyRemote, pv.Differ, replacedPaths(pv)} {
		for _, p := range l {
			if top, _, nested := strings.Cut(p, "/"); !nested || !slices.Contains(include, top) {
				stray = append(stray, p)
			}
		}
	}
	if len(stray) > 0 {
		sort.Strings(stray)
		return out, refuse("this computer and the cloud still differ outside the folders you named: %s. Let the pair sync, or resolve it, then try again. Folder mode was not changed", listSome(stray))
	}
	res, err := m.Inner.ApplyLink(ctx, pr, pv) // user-started: the disable request
	if err != nil || res.Outcome != engine.OK {
		return out, fmt.Errorf("%w. Folder mode was not changed", linkFailed("the whole-pair link", res, err))
	}
	ts := stamp()
	dst := filepath.Join(pr.WorkDir, "units-old-"+ts)
	if err := os.Rename(filepath.Join(pr.WorkDir, "units"), dst); err != nil {
		// Folder mode stays. Put the whole-pair listings aside again so that
		// disabling can be tried again.
		msg := "Folder mode was not changed; disabling again is safe"
		if _, aerr := moveWholeAside(pr.WorkDir, ts); aerr != nil {
			msg = fmt.Sprintf("the whole-pair listings could not be put aside again either (%v). Folder mode was not changed; if disabling fails again, run a repair", aerr)
		}
		return out, fmt.Errorf("the whole-pair link worked but the folder-mode state could not be moved aside: %w. %s", err, msg)
	}
	out.Included = append(out.Included, include...)
	sort.Strings(out.Included)
	out.UnitsKept = dst
	return out, nil
}
