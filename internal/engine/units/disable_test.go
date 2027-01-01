package units

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/trash"
)

// syncUnits is the folder-mode sync the API runs first.
func (p *realPair) syncUnits(ctx context.Context) error {
	res, err := daemonLike(p.r, p.local).Sync(ctx, engine.Request{Local: p.local, Dest: p.remote, WorkDir: p.workDir, TrashRoot: p.pairTrash,
		FiltersFile: p.filters, MaxDeletePercent: 50})
	if err != nil || res.Outcome != engine.OK {
		return errors.New("folder sync failed: " + res.Message)
	}
	return nil
}

func (p *realPair) disable(include ...string) (DisableResult, error) {
	return p.m.DisableFolders(p.ctx, p.pr, include, p.syncUnits)
}

func (p *realPair) wantUnitsIntact(t *testing.T) {
	t.Helper()
	if p.mode(t) != ModeUnits || hasWholeListings(p.workDir) {
		t.Fatal("folder mode must be intact (state present, no whole-pair listings)")
	}
	if m, _ := filepath.Glob(filepath.Join(p.workDir, "units-old-*")); len(m) != 0 {
		t.Fatalf("units dir was moved: %v", m)
	}
}

// TestDisableMainPath: with everything on and identical, nothing is copied,
// renamed or deleted; the units dir is kept aside and the whole sync works,
// including the folder markers inside subfolders (check-access).
func TestDisableMainPath(t *testing.T) {
	p := newRealPair(t, "Work", "Photos")
	if _, err := p.enable(); err != nil {
		t.Fatal(err)
	}
	res, err := p.disable()
	if err != nil {
		t.Fatal(err)
	}
	if p.mode(t) != ModeWhole || !hasWholeListings(p.workDir) {
		t.Fatal("not whole mode with its listings")
	}
	if fi, err := os.Stat(res.UnitsKept); err != nil || !fi.IsDir() || !strings.Contains(res.UnitsKept, "units-old-") {
		t.Fatalf("units dir not kept: %q %v", res.UnitsKept, err)
	}
	if _, err := os.Stat(filepath.Join(res.UnitsKept, "state.json")); err != nil {
		t.Fatal("state not kept aside")
	}
	if p.read(p.local, "Work/keep.txt") != "k-Work" || p.read(p.remote, "Photos/old.txt") != "o-Photos" || !p.exists(p.local, "Work/.cloudferry-marker") {
		t.Fatal("a file changed or a marker vanished")
	}
	if items, _ := (trash.Trash{Root: p.pairTrash}).List(); len(items) != 0 {
		t.Fatalf("disable trashed %+v", items)
	}
	p.put(p.local, "Work/new.txt", "n") // a normal whole sync, with markers in subfolders
	if err := p.syncWhole(p.ctx); err != nil {
		t.Fatal(err)
	}
	if p.read(p.remote, "Work/new.txt") != "n" {
		t.Fatal("whole sync did not upload")
	}
}

func TestDisableRefusedWhenBlocked(t *testing.T) {
	p := newRealPair(t, "Work", "Photos")
	if _, err := p.enable(); err != nil {
		t.Fatal(err)
	}
	var rf Refusal
	st, _ := Store{p.workDir}.Load()
	st.Units[1].LastOutcome = engine.DeleteGuard.String()
	Store{p.workDir}.Save(st)
	if _, err := p.disable(); !errors.As(err, &rf) || !strings.Contains(err.Error(), "delete guard") {
		t.Fatalf("guard: %v", err)
	}
	st.Units[1].LastOutcome = ""
	Store{p.workDir}.Save(st)
	os.RemoveAll(filepath.Join(p.local, "Work")) // missing on one side
	if _, err := p.disable(); !errors.As(err, &rf) || !strings.Contains(err.Error(), "Work") {
		t.Fatalf("missing: %v", err)
	}
	p.wantUnitsIntact(t)
}

func TestDisableRefusedWhenOffFolderNotNamed(t *testing.T) {
	p := newRealPair(t, "Work", "Photos")
	if _, err := p.enable("Photos"); err != nil {
		t.Fatal(err)
	}
	var rf Refusal
	if _, err := p.disable(); !errors.As(err, &rf) || !strings.Contains(err.Error(), "Photos") || !strings.Contains(err.Error(), "include_off") {
		t.Fatalf("unnamed: %v", err)
	}
	if _, err := p.disable("Photos", "Nope"); !errors.As(err, &rf) {
		t.Fatalf("unknown name: %v", err)
	}
	p.wantUnitsIntact(t)
}

// TestDisableOffFolderKeepsBothVersions: the named off folder differs; the
// first link renames the local file and keeps both, copies the one-sided files
// and deletes nothing.
func TestDisableOffFolderKeepsBothVersions(t *testing.T) {
	p := newRealPair(t, "Work", "Photos")
	if _, err := p.enable("Photos"); err != nil {
		t.Fatal(err)
	}
	p.put(p.local, "Photos/keep.txt", "local edit")
	p.put(p.remote, "Photos/keep.txt", "cloud edit, longer")
	p.put(p.local, "Photos/only-l.txt", "l")
	p.put(p.remote, "Photos/only-r.txt", "r")
	if _, err := p.disable("Photos"); err != nil {
		t.Fatal(err)
	}
	if p.mode(t) != ModeWhole {
		t.Fatal("not whole")
	}
	if p.read(p.local, "Photos/keep.txt") != "cloud edit, longer" || p.read(p.remote, "Photos/keep.txt") != "cloud edit, longer" {
		t.Fatalf("original name must hold the cloud version: %q", p.read(p.local, "Photos/keep.txt"))
	}
	found := false
	ents, _ := os.ReadDir(filepath.Join(p.local, "Photos"))
	for _, e := range ents {
		if b, _ := os.ReadFile(filepath.Join(p.local, "Photos", e.Name())); string(b) == "local edit" {
			found = true
			if p.read(p.remote, "Photos/"+e.Name()) != "local edit" {
				t.Fatal("the renamed local copy did not reach the cloud")
			}
		}
	}
	if !found {
		t.Fatal("the local version is lost")
	}
	if p.read(p.local, "Photos/only-r.txt") != "r" || p.read(p.remote, "Photos/only-l.txt") != "l" || p.read(p.remote, "Photos/old.txt") != "o-Photos" {
		t.Fatal("one-sided files not exchanged")
	}
	if items, _ := (trash.Trash{Root: p.pairTrash}).List(); len(items) != 0 {
		t.Fatalf("trashed %+v", items)
	}
}

// TestDisableFailureBeforeMoveKeepsUnits: a failing sync, and a difference the
// named folders do not explain, both leave folder mode and all files as they were.
func TestDisableFailureBeforeMoveKeepsUnits(t *testing.T) {
	p := newRealPair(t, "Work", "Photos")
	if _, err := p.enable("Photos"); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("sync failed")
	if _, err := p.m.DisableFolders(p.ctx, p.pr, []string{"Photos"}, func(context.Context) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("sync error: %v", err)
	}
	p.wantUnitsIntact(t)
	late := func(ctx context.Context) error { // a difference appears in a folder that is on
		if err := p.syncUnits(ctx); err != nil {
			return err
		}
		p.put(p.local, "Work/late.txt", "late")
		return nil
	}
	var rf Refusal
	if _, err := p.m.DisableFolders(p.ctx, p.pr, []string{"Photos"}, late); !errors.As(err, &rf) || !strings.Contains(err.Error(), "late.txt") {
		t.Fatalf("stray difference: %v", err)
	}
	p.wantUnitsIntact(t)
	if p.exists(p.remote, "Work/late.txt") || p.read(p.local, "Work/late.txt") != "late" {
		t.Fatal("a refused disable moved a file")
	}
}
