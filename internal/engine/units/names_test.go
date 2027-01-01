package units

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/testutil"
)

// caseBlind makes this system one where capitals do not tell names apart, as
// Windows is, for one test.
func caseBlind(t *testing.T) {
	t.Helper()
	old := engine.CaseBlind
	engine.CaseBlind = true
	t.Cleanup(func() { engine.CaseBlind = old })
}

func TestCaseClashes(t *testing.T) {
	for _, c := range []struct {
		name         string
		cloud, local []string
		synced       []string // switched-on folders
		want         []string // parts of the one message; none: no clash
	}{
		{name: "same", cloud: []string{"Docs", "New"}, local: []string{"Docs", "Old"}},
		{name: "as Windows writes it", cloud: []string{"a?b", "A"}, local: []string{"a？b", "A"}},
		{name: "two in the cloud", cloud: []string{"docs", "Docs"}, local: []string{"Docs"}, want: []string{`in the cloud: "Docs" and "docs"`}},
		{name: "spelled apart", cloud: []string{"docs"}, local: []string{"Docs"}, want: []string{`"Docs" on this computer is "docs" in the cloud. Give both the same spelling`}},
		{name: "a synced folder spelled apart", cloud: []string{"docs"}, local: []string{"Docs"}, synced: []string{"Docs"}, want: []string{`"Docs" on this computer is "docs" in the cloud. Spell it "Docs" in both places`}},
		{name: "two here", local: []string{"docs", "Docs"}, want: []string{`same folder on this computer: "Docs" and "docs"`}},
		{name: "twice the same name", cloud: []string{"Docs", "Docs"}, local: []string{"Docs", "Docs"}},
	} {
		got := caseClashes(c.cloud, c.local, c.synced...)
		if len(c.want) == 0 {
			if len(got) != 0 {
				t.Errorf("%s: %v", c.name, got)
			}
			continue
		}
		why := got[engine.FoldName("docs")]
		for _, w := range c.want {
			if len(got) != 1 || !strings.Contains(why, w) || !strings.HasPrefix(why, engine.SameName) || !strings.HasSuffix(why, ";") {
				t.Errorf("%s: %v, want %q", c.name, got, w)
			}
		}
	}
}

func TestHomeUnitIsComparedWithItsOwnFolder(t *testing.T) {
	caseBlind(t)
	e := newEnv(t, "pictures") // left over in the pair's folder
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, "Pictures"), 0o755); err != nil {
		t.Fatal(err)
	}
	st := State{Units: []Unit{{Folder: "Pictures", Home: filepath.Join(home, "Pictures")}}}
	tops, err := localTops(e.local, st)
	if err != nil {
		t.Fatal(err)
	}
	if got := caseClashes([]string{"Pictures"}, tops); len(got) != 0 {
		t.Errorf("%v", got)
	}
	if got := caseClashes([]string{"PICTURES"}, tops); len(got) != 1 {
		t.Errorf("the home folder is spelled apart: %v", got)
	}
}

// The run of a system that does not tell capitals apart needs the folders of
// the cloud: without a way to list them it does not start.
func TestNoListerNoRunWhereCapitalsDoNotTell(t *testing.T) {
	caseBlind(t)
	e := newEnv(t, "Docs")
	e.units(t, "", on("Docs", ""))
	f := &fake{}
	if _, err := New(f).Sync(context.Background(), e.req); !errors.Is(err, engine.ErrCannotRun) || len(f.reqs) != 0 {
		t.Fatalf("%v, ran %d", err, len(f.reqs))
	}
}

// A folder of this computer that cannot be read stops the run: a second
// spelling in it would pass unseen.
func TestUnreadableFolderStopsTheRun(t *testing.T) {
	caseBlind(t)
	for _, c := range []struct {
		name string
		home bool // the folder around a home folder, else the folder of the pair
	}{{"the folder of the pair", false}, {"the folder around a home folder", true}} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			locked := e.local
			unit := on("Pictures", "")
			if c.home {
				locked = t.TempDir()
				unit.Home = filepath.Join(locked, "Pictures")
			}
			e.units(t, "", unit)
			testutil.Unreadable(t, locked)
			f := &fake{}
			u := New(f)
			u.Lister = fakeLister{}
			if res, err := u.Sync(context.Background(), e.req); err == nil || len(f.reqs) != 0 {
				t.Errorf("Sync: %v %v, ran %d", res.Outcome, err, len(f.reqs))
			}
			pr := engine.LinkRequest{Local: e.req.Local, Dest: e.req.Dest, WorkDir: e.work, TrashRoot: e.trash, FiltersFile: e.filters}
			if _, _, err := (&Manager{Inner: f, Lister: u.Lister}).List(context.Background(), pr); err == nil {
				t.Error("List went on")
			}
			if err := (&Manager{Lister: fakeLister{}}).refuseOtherSpelling(context.Background(), "remote:Pair", locked, "Docs"); err == nil {
				t.Error("the folder was switched on")
			}
		})
	}
}

// A folder that is gone, in the cloud or here, ends the run the same way where
// capitals do not tell names apart as where they do: never as an empty folder.
func TestGoneFolderEndsTheRunAsElsewhere(t *testing.T) {
	for _, c := range []struct{ name, side, rel string }{
		{"the cloud folder", "cloud", ""}, {"the folder here", "local", ""},
		{"a folder in the cloud", "cloud", "A"}, {"a folder here", "local", "A"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var ends []string
			for _, blind := range []bool{false, true} {
				p := newRealPair(t, "A")
				if _, err := p.m.EnableFolders(p.ctx, p.pr, nil, p.syncWhole); err != nil {
					t.Fatal(err)
				}
				old := engine.CaseBlind
				engine.CaseBlind = blind
				t.Cleanup(func() { engine.CaseBlind = old }) // also after a Fatal
				side := map[string]string{"cloud": p.remote, "local": p.local}[c.side]
				if err := os.RemoveAll(filepath.Join(side, c.rel)); err != nil {
					t.Fatal(err)
				}
				u := New(p.r)
				u.Lister = p.r
				res, err := u.Sync(p.ctx, engine.Request{Local: p.local, Dest: p.remote, WorkDir: p.workDir, TrashRoot: p.pairTrash,
					FiltersFile: p.filters, MaxDeletePercent: 50})
				if err == nil && (res.Outcome == engine.OK || res.Outcome == engine.Retryable) {
					t.Errorf("%v %q", res.Outcome, res.Message)
				}
				engine.CaseBlind = old
				end := fmt.Sprintf("%v %q %v", res.Outcome, res.Message, err)
				dir := filepath.Dir(p.local) // each round has its own; %q doubles its backslashes
				quoted := strings.Trim(strconv.Quote(dir), `"`)
				ends = append(ends, strings.NewReplacer(quoted, "", dir, "", filepath.ToSlash(dir), "").Replace(end))
			}
			if ends[0] != ends[1] {
				t.Errorf("where capitals tell names apart: %s\nwhere they do not: %s", ends[0], ends[1])
			}
		})
	}
}

// In a folder unit too, a folder that holds only ignored files and folders is
// left out by one rule, and that deletes nothing.
func TestRuledOutFolderOfAUnitDeletesNothing(t *testing.T) {
	var ends [2][]string
	for i, blind := range []bool{false, true} {
		p := newRealPair(t, "A")
		if _, err := p.m.EnableFolders(p.ctx, p.pr, nil, p.syncWhole); err != nil {
			t.Fatal(err)
		}
		old := engine.CaseBlind
		engine.CaseBlind = blind
		t.Cleanup(func() { engine.CaseBlind = old }) // also after a Fatal
		mkdir := func(side string, dirs ...string) {
			for _, d := range dirs {
				if err := os.MkdirAll(filepath.Join(side, filepath.FromSlash(d)), 0o755); err != nil {
					t.Fatal(err)
				}
			}
		}
		p.put(p.local, "A/out/x.tmp", "x")
		mkdir(p.local, "A/out/empty", "A/out/deep/er", "A/bare/sub")
		u := New(p.r)
		u.Lister = p.r
		sync := func(step string) {
			t.Helper()
			for range 2 {
				res, err := u.Sync(p.ctx, engine.Request{Local: p.local, Dest: p.remote, WorkDir: p.workDir, TrashRoot: p.pairTrash,
					FiltersFile: p.filters, MaxDeletePercent: 50})
				if err != nil || res.Outcome != engine.OK {
					t.Fatalf("%s: %v %+v", step, err, res)
				}
			}
			ends[i] = append(ends[i], step+": "+strings.Join(tree(t, p.local, p.remote), " "))
		}
		sync("made in A")
		mkdir(p.local, "A/out/here", "A/bare/here")
		mkdir(p.remote, "A/out/there")
		sync("made")
		for _, d := range []string{filepath.Join(p.local, "A", "out", "empty"), filepath.Join(p.remote, "A", "out", "deep", "er"),
			filepath.Join(p.remote, "A", "bare", "sub")} {
			if err := os.Remove(d); err != nil {
				t.Fatal(err)
			}
		}
		sync("removed")
		engine.CaseBlind = old
		got := tree(t, p.local, p.remote)
		for _, side := range []string{"0:", "1:"} {
			for _, d := range []string{"A/bare/here/", "A/out/deep/", "A/out/here/", "A/out/there/", "A/keep.txt", "A/old.txt"} {
				if !slices.Contains(got, side+d) {
					t.Errorf("left out %v: %s%s is gone: %q", blind, side, d, got)
				}
			}
			for _, d := range []string{"A/out/empty/", "A/out/deep/er/", "A/bare/sub/"} {
				if slices.Contains(got, side+d) {
					t.Errorf("left out %v: %s%s is back", blind, side, d)
				}
			}
		}
		if !slices.Contains(got, "0:A/out/x.tmp") || slices.Contains(got, "1:A/out/x.tmp") {
			t.Errorf("left out %v: the ignored file: %q", blind, got)
		}
	}
	if !slices.Equal(ends[0], ends[1]) {
		t.Errorf("without the rules:\n%q\nwith them:\n%q", ends[0], ends[1])
	}
}

// tree is the paths under the roots, a folder with a "/" at its end.
func tree(t *testing.T, roots ...string) []string {
	t.Helper()
	var out []string
	for i, root := range roots {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || p == root {
				return err
			}
			rel, _ := filepath.Rel(root, p)
			line := fmt.Sprintf("%d:%s", i, filepath.ToSlash(rel))
			if d.IsDir() {
				line += "/"
			}
			out = append(out, line)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	slices.Sort(out)
	return out
}

// unitOutcomes runs the units once and gives each unit's outcome and recheck.
func unitOutcomes(t *testing.T, u *Engine, e *env) (engine.Result, map[string]string) {
	t.Helper()
	res, err := u.Sync(context.Background(), e.req)
	if err != nil {
		t.Fatal(err)
	}
	st, err := Store{e.work}.Load()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, x := range st.Units {
		out[x.Folder] = x.LastOutcome
		if x.Recheck {
			out[x.Folder] += " recheck"
		}
	}
	return res, out
}

// A folder spelled apart in the cloud and here stops before any run, and runs
// by itself again once the spellings agree.
func TestFolderSpelledApartStopsAndHeals(t *testing.T) {
	caseBlind(t)
	e := newEnv(t, "docs", "Music")
	e.units(t, "", on("Docs", ""), on("Music", ""))
	f := &fake{}
	u := New(f)
	u.Lister = fakeLister{"Docs", "Music"}
	for range 2 { // an automatic run looks again
		res, got := unitOutcomes(t, u, e)
		if res.Outcome != engine.PartlyBlocked || !res.Recheck || got["Docs"] != "DuplicateNames recheck" || got["Music"] != "OK" {
			t.Fatalf("%v %v %v %q", res.Outcome, res.Recheck, got, res.Message)
		}
		if !strings.Contains(res.Message, `folder Docs needs you: two items with the same name`) || !strings.Contains(res.Message, `"docs" on this computer is "Docs" in the cloud`) {
			t.Fatalf("%q", res.Message)
		}
	}
	if slices.ContainsFunc(f.reqs, func(r engine.Request) bool { return strings.HasSuffix(r.Dest, "Docs") }) {
		t.Fatalf("the folder ran: %+v", f.reqs)
	}
	if err := os.Rename(filepath.Join(e.local, "docs"), filepath.Join(e.local, "Docs")); err != nil {
		t.Fatal(err)
	}
	res, got := unitOutcomes(t, u, e)
	if res.Outcome != engine.OK || res.Recheck || got["Docs"] != "OK" {
		t.Fatalf("%v %v %q", res.Outcome, got, res.Message)
	}

	// The cloud renames its folder: the spelling to keep is the synced one.
	u.Lister = fakeLister{"docs", "Music"}
	res, got = unitOutcomes(t, u, e)
	if res.Outcome != engine.PartlyBlocked || got["Docs"] != "DuplicateNames recheck" || !strings.Contains(res.Message, `"Docs" on this computer is "docs" in the cloud. Spell it "Docs" in both places;`) {
		t.Fatalf("%v %v %q", res.Outcome, got, res.Message)
	}
}

// Two new folders that are one on this system are not switched on by themselves.
func TestAutoNewHoldsFoldersSpelledApart(t *testing.T) {
	caseBlind(t)
	e := newEnv(t, "Music")
	e.units(t, "")
	f := &linkSpy{}
	u := New(f)
	u.Lister = noTwins{fakeLister{"music", "Videos"}}
	if _, err := u.Sync(context.Background(), e.req); err != nil {
		t.Fatal(err)
	}
	for _, l := range f.links {
		if strings.Contains(strings.ToLower(l), "music") {
			t.Fatalf("links: %v", f.links)
		}
	}
	m := &Manager{Inner: f, Lister: u.Lister}
	_, folders, err := m.List(context.Background(), linkOf(e))
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range folders {
		if strings.EqualFold(x.Name, "music") && x.Twin == "" {
			t.Errorf("%q has no reason", x.Name)
		}
	}
}

// A unit whose folder both sides spell in other capitals is that folder, not a
// new one.
func TestListMergesTheSpellingsOfAUnit(t *testing.T) {
	caseBlind(t)
	e := newEnv(t, "DOCS")
	e.units(t, "", on("Docs", "OK"))
	m := &Manager{Inner: &fake{}, Lister: noTwins{fakeLister{"DOCS"}}}
	_, folders, err := m.List(context.Background(), linkOf(e))
	if err != nil || len(folders) != 1 || folders[0].Name != "Docs" || folders[0].State != "on" || folders[0].Where != "both" || folders[0].Twin != "" {
		t.Fatalf("%+v %v", folders, err)
	}
}

func TestSwitchOnRefusesAnotherSpelling(t *testing.T) {
	caseBlind(t)
	for name, c := range map[string]struct {
		local, cloud []string
		units        []Unit
		want         string
	}{
		"the cloud has other capitals": {[]string{"Docs"}, []string{"docs"}, nil, `"Docs" on this computer is "docs" in the cloud`},
		"both have other capitals":     {[]string{"DOCS"}, []string{"DOCS"}, nil, `switch "DOCS" on instead`},
		"two in the cloud":             {nil, []string{"Docs", "docs"}, nil, "in the cloud"},
		"already on":                   {[]string{"docs"}, []string{"docs"}, []Unit{on("docs", "")}, "already switched on as docs"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, c.local...)
			e.units(t, "", c.units...)
			m := &Manager{Inner: &linkSpy{}, Lister: noTwins{fakeLister(c.cloud)}}
			_, err := m.SwitchOnPreview(context.Background(), linkOf(e), "Docs")
			wantRefusal(t, err, c.want)
			if len(c.local) == 0 {
				if _, err := os.Lstat(filepath.Join(e.local, "Docs")); err == nil {
					t.Error("the folder was made")
				}
			}
		})
	}
}

type outOfReach struct{ error }

func (outOfReach) RunOutcome() engine.Outcome { return engine.Offline }

type failingLister struct{ err error }

func (l failingLister) ListDirs(context.Context, string) ([]string, error) { return nil, l.err }

// The cloud is never taken for empty: a listing of the top folders that fails
// runs nothing.
func TestTopListingFailureRunsNothing(t *testing.T) {
	caseBlind(t)
	for want, err := range map[engine.Outcome]error{
		engine.Offline:      outOfReach{errors.New("no route")},
		engine.Retryable:    errors.New("broken"),
		engine.AuthRequired: engine.AuthFailure(engine.AuthRequired, "sign in"),
	} {
		e := newEnv(t, "Docs")
		e.units(t, "", on("Docs", ""))
		f := &fake{}
		u := New(f)
		u.Lister = failingLister{err}
		res, got := unitOutcomes(t, u, e)
		if res.Outcome != want || len(f.reqs) != 0 || got["Docs"] != "" || !strings.HasPrefix(res.Message, "cannot list the folders in the cloud: ") {
			t.Errorf("%v: %v %q, %d runs", want, res.Outcome, res.Message, len(f.reqs))
		}
	}
}
