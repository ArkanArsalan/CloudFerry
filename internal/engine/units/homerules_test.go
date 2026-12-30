package units

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// refuseHome sets the platform's home folder rules for this test: the names
// given are refused, with their reason.
func refuseHome(t *testing.T, reasons map[string]string) {
	t.Helper()
	old := HomeRefuse
	HomeRefuse = func(name, abs string) string {
		if filepath.Base(abs) != name {
			t.Errorf("HomeRefuse(%q, %q): the path is not that of the folder", name, abs)
		}
		return reasons[name]
	}
	t.Cleanup(func() { HomeRefuse = old })
}

// hide marks the files named as hidden or system, as Windows attributes do.
func hide(t *testing.T, names ...string) {
	t.Helper()
	old := hiddenOrSystem
	hiddenOrSystem = func(fi fs.FileInfo) bool { return slices.Contains(names, fi.Name()) || old(fi) }
	t.Cleanup(func() { hiddenOrSystem = old })
}

func listed(t *testing.T, h *homePair) map[string]HomeFolder {
	t.Helper()
	l, err := h.m.ListHomeMode(h.ctx, h.pr)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]HomeFolder{}
	for _, f := range l.Folders {
		out[f.Name] = f
	}
	return out
}

// A refused folder is listed with the reason, cannot be switched on, and a
// cloud folder of a refused name is not created in the home folder.
func TestHomeRefusedFoldersAreNotOffered(t *testing.T) {
	h := newHomeModePair(t)
	refuseHome(t, map[string]string{"AppData": "it holds your programs' data", "appdata": "it holds your programs' data", "Elsewhere": "Windows keeps it elsewhere"})
	h.put(h.home, "AppData/x.txt", "x")
	h.put(h.home, "Docs/d.txt", "d")
	h.put(h.remote, "Elsewhere/e.txt", "e")
	got := listed(t, h)
	if f := got["AppData"]; f.State != "off" || f.Reason != "it holds your programs' data" {
		t.Errorf("AppData: %+v", f)
	}
	if f := got["Elsewhere"]; f.State != "off" || f.Where != "cloud" || f.Reason != "Windows keeps it elsewhere" || f.Note != "" {
		t.Errorf("a cloud folder of a refused name: %+v", f)
	}
	if f := got["Docs"]; f.Reason != "" {
		t.Errorf("Docs: %+v", f)
	}
	for _, name := range []string{"AppData", "Elsewhere"} {
		_, err := h.m.HomePreview(h.ctx, h.pr, name)
		var rf Refusal
		if !errors.As(err, &rf) || !strings.Contains(err.Error(), got[name].Reason) {
			t.Errorf("%s: preview: %v", name, err)
		}
		if _, err := h.m.HomeApply(h.ctx, h.pr, name, "token"); !errors.As(err, &rf) {
			t.Errorf("%s: apply: %v", name, err)
		}
	}
	if h.exists(h.home, "Elsewhere") {
		t.Error("the refused folder was created in the home folder")
	}
	if h.exists(h.remote, "AppData") {
		t.Error("something of the refused folder reached the cloud")
	}
	// The list of a pair that is not in home mode shows the reason too.
	mode, l, err := h.m.ListHome(h.pr)
	if err != nil {
		t.Fatal(mode, err)
	}
	for _, f := range l {
		if f.Name == "AppData" && f.Reason == "" {
			t.Errorf("ListHome: %+v", f)
		}
	}
}

// Hidden and system folders are not offered at all, like dot folders.
func TestHomeHiddenFoldersAreNotListed(t *testing.T) {
	h := newHomeModePair(t)
	os.MkdirAll(filepath.Join(h.home, "Quiet"), 0o755)
	os.MkdirAll(filepath.Join(h.home, "Docs"), 0o755)
	h.put(h.home, "seen.txt", "1")
	h.put(h.home, "unseen.txt", "22")
	hide(t, "Quiet", "unseen.txt")
	l, err := h.m.ListHomeMode(h.ctx, h.pr)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range l.Folders {
		names = append(names, f.Name)
	}
	if !slices.Equal(names, []string{"Docs"}) || l.Root.Count != 1 || l.Root.Size != 1 {
		t.Fatalf("folders %v, root %+v", names, l.Root)
	}
	_, plain, err := h.m.ListHome(h.pr)
	if err != nil || len(plain) != 1 || plain[0].Name != "Docs" {
		t.Fatalf("ListHome: %+v %v", plain, err)
	}
	// A folder that is on stays listed when it gets hidden: it can be switched
	// off, and its runs stop with the reason.
	h.switchOn("Docs")
	hide(t, "Docs")
	_, plain, err = h.m.ListHome(h.pr)
	if err != nil || len(plain) != 1 || plain[0].Name != "Docs" || plain[0].State != "on" {
		t.Fatalf("ListHome of a hidden folder that is on: %+v %v", plain, err)
	}
	if got := listed(t, h)["Docs"]; got.State != "on" {
		t.Fatalf("home mode: %+v", got)
	}
}

// A folder that is refused after it was switched on stops with the reason, and
// nothing is deleted on either side.
func TestHomeFolderThatBecomesRefusedStops(t *testing.T) {
	h := newHomeModePair(t)
	h.put(h.home, "Docs/a.txt", "a")
	h.put(h.home, "Docs/b.txt", "b")
	h.put(h.home, "Work/w.txt", "w")
	h.switchOn("Docs")
	h.switchOn("Work")
	refuseHome(t, map[string]string{"Docs": "Windows keeps it elsewhere"})
	os.Remove(filepath.Join(h.home, "Docs", "a.txt"))
	os.Remove(filepath.Join(h.remote, "Docs", "b.txt"))
	h.put(h.home, "Work/new.txt", "n")
	res := h.syncUnits()
	if res.Outcome != engine.PartlyBlocked || len(res.Blocked) != 1 || res.Blocked[0].Folder != "Docs" ||
		res.Blocked[0].Outcome != engine.AccessCheckFailed || !strings.Contains(res.Blocked[0].Reason, "Windows keeps it elsewhere") {
		t.Fatalf("run: %+v", res)
	}
	if !h.exists(h.remote, "Docs/a.txt") || !h.exists(h.home, "Docs/b.txt") {
		t.Fatal("a delete was carried over")
	}
	if h.read(h.remote, "Work/new.txt") != "n" {
		t.Error("the other folder did not sync")
	}
}

// A new cloud folder of a refused name is held, never created by itself.
func TestAutoNewHomeSkipsRefused(t *testing.T) {
	h := newHomeModePair(t)
	h.syncUnits() // the first look records what is there
	refuseHome(t, map[string]string{"AppData": "it holds your programs' data"})
	h.put(h.remote, "AppData/x.txt", "x")
	h.put(h.remote, "Fine/f.txt", "f")
	h.syncUnits()
	if h.read(h.home, "Fine/f.txt") != "f" {
		t.Fatal("the other new folder was not switched on")
	}
	if h.exists(h.home, "AppData") {
		t.Fatal("the refused folder was created")
	}
	st, err := Store{h.workDir}.Load()
	if err != nil {
		t.Fatal(err)
	}
	if indexOf(st.Units, "AppData") >= 0 || !slices.Contains(st.Held, "AppData") {
		t.Fatalf("state: %+v", st)
	}
}

// A hidden or system file in the home folder that no rule leaves out stops the
// files in the home folder, names the file, and leaves the folders alone.
func TestHomeHiddenFileStopsOnlyTheHomeFiles(t *testing.T) {
	h := newHomeModePair(t)
	if err := os.WriteFile(h.filters, []byte("+ .cloudferry-marker\n- desktop.ini\n- desktop.ini/**\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.put(h.home, "top.txt", "t")
	h.put(h.home, "gone.txt", "g")
	h.put(h.home, "desktop.ini", "covered by a rule")
	h.put(h.home, "secret.dat", "s")
	h.put(h.home, "Docs/d.txt", "d")
	hide(t, "desktop.ini", "secret.dat")
	_, err := h.m.RootPreview(h.ctx, h.pr)
	var rf Refusal
	if !errors.As(err, &rf) || !strings.Contains(err.Error(), "secret.dat") {
		t.Fatalf("preview: %v", err)
	}
	if h.exists(h.remote, "secret.dat") || h.exists(h.remote, ".cloudferry-marker") {
		t.Fatal("something reached the cloud")
	}
	os.Remove(filepath.Join(h.home, "secret.dat"))
	pv, err := h.m.RootPreview(h.ctx, h.pr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.RootApply(h.ctx, h.pr, pv.Token); err != nil {
		t.Fatal(err)
	}
	h.switchOn("Docs")

	h.put(h.home, "secret.dat", "s")
	os.Remove(filepath.Join(h.home, "gone.txt"))
	h.put(h.home, "Docs/new.txt", "n")
	res := h.syncUnits()
	if res.Outcome != engine.PartlyBlocked || len(res.Blocked) != 1 || res.Blocked[0].Folder != "" ||
		!strings.Contains(res.Blocked[0].Reason, "secret.dat") {
		t.Fatalf("run: %+v", res)
	}
	if !h.exists(h.remote, "gone.txt") || h.exists(h.remote, "secret.dat") || h.exists(h.remote, "desktop.ini") {
		t.Error("the files in the home folder were synced")
	}
	if h.read(h.remote, "Docs/new.txt") != "n" {
		t.Error("the folder did not sync")
	}
}

// The first link of a folder that holds Windows' shortcuts leaves their names
// out; a later rewrite of its filters keeps that, and the list says so.
func TestHomeFolderShortcutsStayLeftOut(t *testing.T) {
	h := newHomeModePair(t)
	names := []string{"My Music"}
	h.r.Shortcuts = func(local string) ([]string, error) {
		if filepath.Base(local) == "Documents" {
			return names, nil
		}
		return nil, nil
	}
	h.r.InnerMounts = func(local string) ([]string, error) {
		var out []string
		if filepath.Base(local) == "Documents" {
			for _, n := range names {
				out = append(out, filepath.Join(local, n))
			}
		}
		return out, nil
	}
	h.put(h.home, "Documents/a.txt", "a")
	h.put(h.remote, "Documents/my music/c.txt", "cloud")
	os.MkdirAll(filepath.Join(h.remote, "Documents", "MY VIDEOS", "empty"), 0o755) // not even an empty folder
	h.put(h.remote, "Documents/sub/My Music/deep.txt", "deep")
	h.switchOn("Documents")
	unit := unitFiltersPath(h.filters, FolderID("Documents"))
	before, err := os.ReadFile(unit)
	if err != nil || !engine.HasShortcutRules(before) {
		t.Fatalf("unit filters: %v\n%s", err, before)
	}
	check := func(step string) {
		t.Helper()
		res := h.syncUnits()
		if res.Outcome != engine.OK || !slices.Contains(res.Skipped, "Documents/My Music") || !slices.Contains(res.Skipped, "Documents/My Videos") {
			t.Fatalf("%s: %+v", step, res)
		}
		if h.exists(h.home, "Documents/my music") || h.exists(h.home, "Documents/MY VIDEOS") ||
			h.read(h.remote, "Documents/my music/c.txt") != "cloud" || !h.exists(h.remote, "Documents/MY VIDEOS/empty") {
			t.Fatalf("%s: a cloud folder of the names was touched", step)
		}
		if h.read(h.home, "Documents/sub/My Music/deep.txt") != "deep" {
			t.Fatalf("%s: a folder of the user's own did not sync", step)
		}
		if after, _ := os.ReadFile(unit); string(after) != string(before) {
			t.Fatalf("%s: the filters changed:\n%s", step, after)
		}
		if f := listed(t, h)["Documents"]; f.State != "on" || !strings.Contains(f.Note, "My Music, My Pictures and My Videos") {
			t.Fatalf("%s: %+v", step, f)
		}
	}
	check("with the shortcut")
	names = nil // gone later: the names stay left out
	check("without the shortcut")

	_, l, err := h.m.ListHome(h.pr)
	if err != nil || len(l) != 1 || !strings.Contains(l[0].Note, "My Music") {
		t.Fatalf("ListHome: %+v %v", l, err)
	}
}

// The pair's own shortcut rules are for the top of the pair only.
func TestShortcutRulesInFiltersFiles(t *testing.T) {
	pair := engine.AddShortcutRules([]byte("+ .cloudferry-marker\n- *.tmp\n- *.tmp/**\n"))
	b, err := folderFilters(pair, "My Music")
	if err != nil || string(b) != "+ .cloudferry-marker\n- *.tmp\n- *.tmp/**\n" {
		t.Fatalf("folder: %q %v", b, err)
	}
	// The root unit of the pair sees the top of the pair. (The one of a home
	// mode pair excludes every folder by itself.)
	if out := rootFilters(pair); !engine.HasShortcutRules(out) {
		t.Errorf("root filters lost the rules:\n%s", out)
	}
	ignored := ignoreMatcher(pair)
	for name, want := range map[string]bool{"My Music": true, "my MUSIC": true, "My Videos": true, "My Music 2": false, "Music": false, "a.tmp": true} {
		if ignored(name) != want {
			t.Errorf("ignored(%q) = %v, want %v", name, !want, want)
		}
	}
}
