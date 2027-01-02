package units

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// homePair is a realPair in folder mode plus a fake home folder (a temp dir).
type homePair struct {
	*realPair
	home string
	deny map[string]string // name -> refusal text of the fake path check
}

func newHomePair(t *testing.T, folders ...string) *homePair {
	t.Helper()
	p := newRealPair(t, folders...)
	h := &homePair{realPair: p, home: t.TempDir(), deny: map[string]string{}}
	p.m.HomeDir = h.home
	p.m.HomeCheck = h.check
	if _, err := p.enable(); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *homePair) check(_, name string) (string, error) {
	if why := h.deny[name]; why != "" {
		return "", errors.New(why)
	}
	return filepath.Join(h.home, name), nil
}

func (h *homePair) engine() *Engine {
	e := New(h.r)
	e.HomeCheck, e.Lister, e.HomeDir = h.check, h.r, h.home
	return e
}

func (h *homePair) syncUnits() engine.Result {
	h.t.Helper()
	res, err := h.engine().Sync(h.ctx, engine.Request{Local: h.local, Dest: h.remote, WorkDir: h.workDir, TrashRoot: h.pairTrash,
		FiltersFile: h.filters, MaxDeletePercent: 50})
	if err != nil {
		h.t.Fatal(err)
	}
	return res
}

func (h *homePair) switchOn(name string) {
	h.t.Helper()
	pv, err := h.m.HomePreview(h.ctx, h.pr, name)
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.m.HomeApply(h.ctx, h.pr, name, pv.Token); err != nil {
		h.t.Fatal(err)
	}
}

// A home folder (with a space in its name) syncs in place, both ways, with
// <remote>/<name>; the pair's own folder never gets a copy; ListHome shows
// on/off and leaves out hidden folders and symlinks.
func TestHomeFolderSyncsInPlace(t *testing.T) {
	h := newHomePair(t, "Work")
	const name = "My Docs"
	h.put(h.home, name+"/a.txt", "from home")
	h.put(h.remote, name+"/b.txt", "from cloud")
	os.MkdirAll(filepath.Join(h.home, ".hidden"), 0o755)
	os.Symlink(h.home, filepath.Join(h.home, "link"))
	os.MkdirAll(filepath.Join(h.home, "Other"), 0o755)
	h.switchOn(name)
	h.syncUnits()
	if h.read(h.remote, name+"/a.txt") != "from home" || h.read(h.home, name+"/b.txt") != "from cloud" {
		t.Fatal("not synced both ways in place")
	}
	if h.exists(h.local, name) {
		t.Fatal("a copy appeared inside the pair's local folder")
	}
	h.put(h.remote, name+"/a.txt", "edited in cloud")
	h.syncUnits()
	if h.read(h.home, name+"/a.txt") != "edited in cloud" {
		t.Fatal("cloud edit did not reach the home folder")
	}
	mode, l, err := h.m.ListHome(h.pr)
	if err != nil || mode != ModeUnits {
		t.Fatal(mode, err)
	}
	var got []string
	for _, f := range l {
		got = append(got, f.Name+"="+f.State)
	}
	if strings.Join(got, ",") != "My Docs=on,Other=off" {
		t.Fatalf("list: %v", got)
	}
}

// Whole mode needs the EnableFolders migration first (said in the error, not
// done silently); a normal folder unit with the same name refuses the home folder.
func TestHomeRefusals(t *testing.T) {
	w := newRealPair(t, "Work")
	w.m.HomeDir = t.TempDir()
	w.m.HomeCheck = func(_, n string) (string, error) { return filepath.Join(w.m.HomeDir, n), nil }
	os.MkdirAll(filepath.Join(w.m.HomeDir, "Docs"), 0o755)
	_, err := w.m.HomePreview(w.ctx, w.pr, "Docs")
	var rf Refusal
	if !errors.As(err, &rf) || !strings.Contains(err.Error(), "enable folder mode first") {
		t.Fatalf("whole mode: %v", err)
	}
	want := `("cloudferry folders enable <pair>"), then switch the home folder on`
	if runtime.GOOS == "windows" {
		want = `(in CloudFerry: "Choose folders…"), then switch the home folder on`
	}
	if !strings.Contains(err.Error(), want) {
		t.Errorf("%q, want %q", err, want)
	}
	if w.mode(t) != ModeWhole {
		t.Fatal("silently migrated")
	}
	h := newHomePair(t, "Work")
	os.MkdirAll(filepath.Join(h.home, "Work"), 0o755)
	name := "~/Work" // Windows has no "~/"
	if runtime.GOOS == "windows" {
		name = `%USERPROFILE%\Work`
	}
	if _, err := h.m.HomePreview(h.ctx, h.pr, "Work"); !errors.As(err, &rf) || !strings.Contains(err.Error(), "already synced as a normal folder") ||
		!strings.Contains(err.Error(), "if you want to sync "+name+" instead") {
		t.Fatalf("same name as a normal unit: %v", err)
	}
	h.deny["Docs"] = "it is a mount point"
	os.MkdirAll(filepath.Join(h.home, "Docs"), 0o755)
	if _, err := h.m.HomePreview(h.ctx, h.pr, "Docs"); !errors.As(err, &rf) || !strings.Contains(err.Error(), "mount point") {
		t.Fatalf("path check: %v", err)
	}
	if _, err := h.m.HomePreview(h.ctx, h.pr, ".config"); err == nil {
		t.Fatal("hidden folder accepted")
	}
}

// Switching off keeps the home folder and the cloud copy; remove-local is refused.
func TestHomeSwitchOffNeverDeletes(t *testing.T) {
	h := newHomePair(t)
	h.put(h.home, "Docs/a.txt", "keep me")
	h.switchOn("Docs")
	h.syncUnits()
	if _, err := h.m.SwitchOff(h.pr, "Docs", true); err == nil || !strings.Contains(err.Error(), "never removes") {
		t.Fatalf("remove-local: %v", err)
	}
	if _, err := h.m.SwitchOff(h.pr, "Docs", false); err != nil {
		t.Fatal(err)
	}
	if h.read(h.home, "Docs/a.txt") != "keep me" || h.read(h.remote, "Docs/a.txt") != "keep me" {
		t.Fatal("switch-off touched a file")
	}
	h.syncUnits()
	if h.read(h.home, "Docs/a.txt") != "keep me" {
		t.Fatal("a sync after switch-off touched the home folder")
	}
}

// Before every run the path check is repeated: when it fails, the unit is not
// run (nothing moves) and the reason says so.
func TestHomeRunTimeCheck(t *testing.T) {
	h := newHomePair(t)
	h.put(h.home, "Docs/a.txt", "x")
	h.switchOn("Docs")
	h.syncUnits()
	h.deny["Docs"] = "it became a symbolic link"
	h.put(h.remote, "Docs/new.txt", "n")
	os.Remove(filepath.Join(h.home, "Docs", "a.txt"))
	res := h.syncUnits()
	if res.Outcome == engine.OK || !strings.Contains(res.Message, "not safe to sync") {
		t.Fatalf("%+v", res)
	}
	if h.exists(h.home, "Docs/new.txt") || !h.exists(h.remote, "Docs/a.txt") {
		t.Fatal("the unit ran although its check failed")
	}
}

// A new folder on ONE side only is switched on by a full run; one on both
// sides still waits ("new"); a home folder is never switched on by itself.
func TestNewOneSidedFoldersSwitchOnAutomatically(t *testing.T) {
	h := newHomePair(t, "Work")
	h.put(h.local, "FromLaptop/l.txt", "l")
	h.put(h.remote, "FromPhone/p.txt", "p")
	h.put(h.local, "Both/x.txt", "local")
	h.put(h.remote, "Both/y.txt", "cloud")
	h.put(h.home, "Pictures/z.txt", "z")
	h.syncUnits()
	if h.read(h.remote, "FromLaptop/l.txt") != "l" || h.read(h.local, "FromPhone/p.txt") != "p" {
		t.Fatal("one-sided folders were not switched on")
	}
	_, fl, err := h.m.List(h.ctx, h.pr)
	if err != nil {
		t.Fatal(err)
	}
	st := map[string]string{}
	for _, f := range fl {
		st[f.Name] = f.State
	}
	if fmt.Sprint(st) != "map[Both:new FromLaptop:on FromPhone:on Work:on]" {
		t.Fatalf("states %v", st)
	}
	if h.exists(h.remote, "Both/x.txt") || h.exists(h.local, "Both/y.txt") || h.exists(h.remote, "Pictures") {
		t.Fatal("a folder on both sides, or a home folder, was linked by itself")
	}
}

// A home unit's trashed files are adopted with a marker, so a restore knows
// they belong to the home folder (D-046); a normal folder's are not marked.
func TestAdoptTrashMarksHomeRuns(t *testing.T) {
	pairTrash, home := t.TempDir(), filepath.Join(t.TempDir(), "Documents")
	for _, h := range []string{home, ""} {
		stage := filepath.Join(pairTrash, ".units-x")
		os.MkdirAll(filepath.Join(stage, "20260101T000000Z-1"), 0o755)
		os.WriteFile(filepath.Join(stage, "20260101T000000Z-1", "a.txt"), []byte("x"), 0o600)
		var res engine.Result
		if err := adoptTrash(pairTrash, stage, "Documents", h, &res); err != nil {
			t.Fatal(err)
		}
		id := filepath.Base(res.TrashDir)
		folder, got, ok := HomeRun(pairTrash, id)
		if h != "" && (!ok || folder != "Documents" || got != home) {
			t.Errorf("home run not marked: %q %q %v", folder, got, ok)
		}
		if h == "" && ok {
			t.Errorf("a normal folder's run was marked")
		}
	}
}
