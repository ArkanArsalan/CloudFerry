package units

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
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
	if got := caseClashes([]string{"Pictures"}, localTops(e.local, st)); len(got) != 0 {
		t.Errorf("%v", got)
	}
	if got := caseClashes([]string{"PICTURES"}, localTops(e.local, st)); len(got) != 1 {
		t.Errorf("the home folder is spelled apart: %v", got)
	}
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
