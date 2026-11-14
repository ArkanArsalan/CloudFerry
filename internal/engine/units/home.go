package units

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// Home folders (D-046): a top-level, non-hidden folder of the user's home
// (for example ~/Documents) syncs two-way, in place, with <remote>/<name>. It
// is a folder unit whose local path is the home folder itself. Switching on
// is the same preview-then-apply first link as for any folder; switching off
// is SwitchOff, which never removes a home folder.

// HomeFolder is one candidate as ListHome shows it.
type HomeFolder struct {
	Name    string
	State   string // "on" or "off"
	Reason  string // why an "off" folder cannot be switched on now, "" if it can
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
		if i := indexOf(st.Units, n); i >= 0 && st.Units[i].On && st.Units[i].Home != "" {
			hf.State, hf.Outcome = "on", st.Units[i].LastOutcome
		} else if _, err := m.homeJob(context.Background(), pr, n, true); err != nil {
			hf.Reason = err.Error()
		}
		out = append(out, hf)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return st.Mode, out, nil
}

// homeJob validates a home folder switch-on and prepares the link request
// (filters file, fresh work dir). With dry it only validates.
func (m *Manager) homeJob(ctx context.Context, pr engine.LinkRequest, name string, dry bool) (engine.LinkRequest, error) {
	if err := needPaths(pr); err != nil {
		return engine.LinkRequest{}, err
	}
	if err := checkFolder(name); err != nil {
		return engine.LinkRequest{}, refuse("%v", err)
	}
	if strings.HasPrefix(name, ".") {
		return engine.LinkRequest{}, refuse("%s is a hidden folder; only visible folders of your home folder can be switched on", name)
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
		return engine.LinkRequest{}, refuse("%s in the cloud is already synced as a normal folder inside %s; switch that folder off first if you want to sync ~/%s instead", name, pr.Local, name)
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
	real, err := m.HomeCheck(pr.WorkDir, name)
	if err != nil {
		return engine.LinkRequest{}, refuse("%v", err)
	}
	id := FolderID(name)
	req := engine.LinkRequest{Local: real, Dest: joinDest(pr.Dest, name), TrashRoot: filepath.Join(pr.TrashRoot, ".units-"+id),
		WorkDir: unitWorkDir(pr.WorkDir, id), FiltersFile: unitFiltersPath(pr.FiltersFile, id)}
	if dry {
		return req, nil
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
	req, err := m.homeJob(ctx, pr, name, false)
	if err != nil {
		return engine.Preview{}, err
	}
	return m.Inner.PreviewLink(ctx, req)
}

// HomeApply performs the fresh first link of a previewed home folder (the
// token is the preview's) and records it as on. Nothing is deleted: differing
// files keep both versions (D-030).
func (m *Manager) HomeApply(ctx context.Context, pr engine.LinkRequest, name, token string) (engine.Result, error) {
	req, err := m.homeJob(ctx, pr, name, false)
	if err != nil {
		return engine.Result{}, err
	}
	return m.applyUnit(ctx, pr, req, name, token, req.Local)
}
