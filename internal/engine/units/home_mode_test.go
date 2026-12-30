package units

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/testutil"
)

// newHomeModePair is a home mode pair (D-048) between a fake home folder and a
// fake cloud folder, both temp dirs, with the real rclone. The engine's work dir
// and the trash are inside the fake home, in hidden folders, as in real life.
func newHomeModePair(t *testing.T) *homePair {
	t.Helper()
	p := newRealPair(t) // only for the rclone setup; its folders are not used
	h := &homePair{realPair: p, home: t.TempDir(), deny: map[string]string{}}
	p.local = h.home
	p.remote = filepath.Join(t.TempDir(), "Fedora Link")
	os.MkdirAll(p.remote, 0o755)
	p.workDir = filepath.Join(h.home, ".local", "state", "cloudferry", "w")
	p.pairTrash = filepath.Join(h.home, ".local", "share", "cloudferry", "t")
	p.pr = engine.LinkRequest{Local: h.home, Dest: p.remote, WorkDir: p.workDir, TrashRoot: p.pairTrash, FiltersFile: p.filters}
	p.m.HomeDir, p.m.HomeCheck = h.home, h.check
	if err := (Store{p.workDir}).Save(State{Mode: ModeUnits, HomeMode: true, Root: Unit{ID: RootID}}); err != nil {
		t.Fatal(err)
	}
	return h
}

// The root unit of a home mode pair sees only the visible files directly in
// the home folder: nothing below the top level and no hidden entry is ever read
// or changed, on either side (even unreadable ones, which would fail a run that
// looked at them). Both directions, delete included, stay at the top level.
func TestHomeModeRootNeverLeavesTopLevel(t *testing.T) {
	h := newHomeModePair(t)
	h.put(h.home, "top.txt", "t")
	h.put(h.home, "gone.txt", "g")
	h.put(h.home, ".bashrc", "secret")
	h.put(h.home, ".ssh/id", "key")
	h.put(h.home, "Docs/inner.txt", "i")
	h.put(h.home, "Docs/.h", "h")
	h.put(h.remote, "cloudtop.txt", "c")
	h.put(h.remote, ".cloudhidden", "ch")
	h.put(h.remote, "Folder/c.txt", "cf")
	locked := []string{filepath.Join(h.home, ".locked"), filepath.Join(h.home, "Locked")}
	for _, d := range locked {
		os.MkdirAll(d, 0o755)
		testutil.Unreadable(t, d)
	}
	pv, err := h.m.RootPreview(h.ctx, h.pr)
	if err != nil {
		t.Fatal(err)
	}
	if len(pv.OnlyLocal) != 2 || len(pv.OnlyRemote) != 1 || len(pv.Differ) != 0 {
		t.Fatalf("preview saw more or less than the top-level files: %+v", pv)
	}
	if _, err := h.m.RootApply(h.ctx, h.pr, pv.Token); err != nil {
		t.Fatal(err)
	}
	h.put(h.home, "top.txt", "t2")
	os.Remove(filepath.Join(h.home, "gone.txt"))
	h.put(h.home, "Docs/inner.txt", "i2")
	if res := h.syncUnits(); res.Outcome != engine.OK {
		t.Fatalf("run: %+v", res)
	}
	for _, c := range []struct{ side, rel, want string }{
		{h.remote, "top.txt", "t2"}, {h.home, "cloudtop.txt", "c"},
		{h.home, ".bashrc", "secret"}, {h.home, ".ssh/id", "key"}, {h.home, "Docs/inner.txt", "i2"}, {h.home, "Docs/.h", "h"},
		{h.remote, "Folder/c.txt", "cf"}, {h.remote, ".cloudhidden", "ch"},
	} {
		if got := h.read(c.side, c.rel); got != c.want {
			t.Errorf("%s: %q, want %q", c.rel, got, c.want)
		}
	}
	for _, rel := range []string{".bashrc", ".ssh", "Docs", "Locked", ".locked", ".local", "gone.txt"} {
		if h.exists(h.remote, rel) {
			t.Errorf("%s reached the cloud folder", rel)
		}
	}
	if h.exists(h.home, "Folder") || h.exists(h.home, ".cloudhidden") {
		t.Error("a cloud folder or hidden file reached the home folder")
	}
	if got := string(homeRootFilters([]byte("+ .cloudferry-marker\n- *.tmp\n"))); !strings.HasPrefix(got, "+ /.cloudferry-marker\n- /.*\n") ||
		!strings.Contains(got, "- /*/\n- /*/**\n") || strings.Contains(got, "+ .cloudferry-marker") {
		t.Errorf("filters: %q", got)
	}
}

// The list shows every visible folder of the home folder plus cloud-only ones
// (no hidden, no symlink), the top-level files, and switching a cloud-only
// folder on creates ~/<name> and downloads it.
func TestHomeModeListAndCloudOnlySwitchOn(t *testing.T) {
	h := newHomeModePair(t)
	h.put(h.home, "Documents/a.txt", "a")
	h.put(h.home, "Pictures/p.jpg", "p")
	h.put(h.home, "note.txt", "12345")
	h.put(h.home, ".config/x", "x")
	os.Symlink(h.home, filepath.Join(h.home, "link"))
	h.put(h.remote, "Documents/b.txt", "b")
	h.put(h.remote, "Trips/t.txt", "trip")
	l, err := h.m.ListHomeMode(h.ctx, h.pr)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range l.Folders {
		got = append(got, f.Name+"="+f.Where+"/"+f.State)
	}
	if strings.Join(got, ",") != "Documents=both/off,Pictures=local/off,Trips=cloud/off" {
		t.Fatalf("list: %v", got)
	}
	if l.Root.On || l.Root.Count != 1 || l.Root.Size != 5 {
		t.Fatalf("root files: %+v", l.Root)
	}
	h.switchOn("Trips")
	if h.read(h.home, "Trips/t.txt") != "trip" {
		t.Fatal("cloud-only folder was not created and downloaded")
	}
	if _, err := h.m.RootPreview(h.ctx, h.pr); err != nil || h.exists(h.home, "Documents/b.txt") {
		t.Fatal("previewing the files touched a folder", err)
	}
	if _, err := h.m.RootOff(h.pr); err == nil {
		t.Fatal("off for a unit that is not on should be refused")
	}
}

// D-048 (d): the first look at the cloud only records what is there; later, a
// cloud folder made on another device is created in ~ and switched on, one that
// meets an existing ~/<name> stays off with a reason, and a folder made in ~ is
// never switched on.
func TestHomeModeNewFolders(t *testing.T) {
	h := newHomePair0(t)
	h.put(h.remote, "Old/o.txt", "o")
	h.syncUnits() // baseline: Old was already there, so nothing is created
	if h.exists(h.home, "Old") {
		t.Fatal("a folder that was in the cloud before the first look was created")
	}
	h.put(h.remote, "Fresh/f.txt", "f")
	h.put(h.remote, "Clash/c.txt", "c")
	h.put(h.home, "Clash/mine.txt", "m")
	h.put(h.home, "Mine/m.txt", "m")
	h.syncUnits()
	if h.read(h.home, "Fresh/f.txt") != "f" {
		t.Fatal("new cloud folder was not created in the home folder")
	}
	if st, _ := (Store{h.workDir}).Load(); indexOf(st.Units, "Fresh") < 0 || !st.Units[indexOf(st.Units, "Fresh")].On ||
		st.Units[indexOf(st.Units, "Fresh")].Home == "" {
		t.Fatalf("Fresh is not a switched-on home folder: %+v", st.Units)
	}
	if h.exists(h.remote, "Mine") || h.exists(h.home, "Old") || h.read(h.home, "Clash/mine.txt") != "m" || h.exists(h.home, "Clash/c.txt") {
		t.Fatal("a folder was switched on that must stay off")
	}
	l, err := h.m.ListHomeMode(h.ctx, h.pr)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range l.Folders {
		switch f.Name {
		case "Clash":
			if f.State != "off" || f.Note == "" || f.Reason != "" {
				t.Errorf("Clash should ask the user: %+v", f)
			}
		case "Mine", "Old":
			if f.State != "off" {
				t.Errorf("%s switched on", f.Name)
			}
		}
	}
}

// newHomePair0 is a home mode pair with an empty home folder, ready to run.
func newHomePair0(t *testing.T) *homePair { return newHomeModePair(t) }
