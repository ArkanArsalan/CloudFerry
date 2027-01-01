package rclonecmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/testutil"
)

// A run on Windows stops when bisync's list of changes shows that it is about to
// lose a version to a spelling that appeared after the check.
func TestRunStopsBeforeARenamedFileIsWrittenOver(t *testing.T) {
	line := func(msg string) string {
		b, err := json.Marshal(map[string]string{"level": "info", "msg": msg})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// As rclone 1.75.2 writes them, colours and all.
	changed := line("- \u001b[36mPath1\u001b[0m    \u001b[35m\u001b[33mFile changed: \u001b[35msize (larger)\u001b[0m, \u001b[35mtime (newer)\u001b[0m\u001b[0m\u001b[0m - \u001b[36mdocs/a - 1.txt\u001b[0m")
	created := line("- Path1    File is new               - docs/a - 1.txt")
	gone := line("- \u001b[34mPath2\u001b[0m    \u001b[35m\u001b[31mFile was deleted\u001b[0m\u001b[0m          - \u001b[36mdocs/a - 1.txt\u001b[0m")
	renamed := line("- \u001b[34mPath2\u001b[0m    \u001b[35m\u001b[32mFile is new\u001b[0m\u001b[0m               - \u001b[36mDocs/A - 1.txt\u001b[0m")
	// The names that both sides had at the check. The pair that looks alike to
	// rclone keeps it from pairing two spellings itself.
	listed := []string{"docs/", "docs/a - 1.txt", "a\u202fb.txt"}
	alike := slices.Concat(listed, []string{"\u0130.txt", "i.txt"})
	newInCloud := func(name string) string { return line("- Path2    File is new    - " + name) }
	for _, c := range []struct {
		name  string
		names []string // listed at the check
		lines []string
		stops bool
	}{
		{"renamed and changed here", nil, []string{changed, gone, renamed}, true},
		{"renamed and new here", nil, []string{created, gone, renamed}, true},
		{"new on both sides, spelled apart", nil, []string{created, renamed}, true},
		{"changed here, new in the cloud under other capitals", nil, []string{changed, renamed}, true},
		{"new on both sides, spelled alike", nil, []string{created, newInCloud("docs/a - 1.txt")}, false},
		{"renamed alike on both sides", nil, []string{line("- Path1    File was deleted          - docs/a - 1.txt"), line("- Path1    File is new    - Docs/A - 1.txt"), gone, renamed}, false},
		{"renamed and not changed here", nil, []string{gone, renamed}, false},
		{"renamed and deleted here", nil, []string{line("- Path1    File was deleted          - docs/a - 1.txt"), gone, renamed}, false},
		{"another file is new", nil, []string{changed, gone, newInCloud("docs/b.txt")}, false},
		{"changed in the cloud, not renamed", nil, []string{changed, line("- Path2    File changed: time (newer)    - docs/a - 1.txt")}, false},
		{"back after it was deleted", nil, []string{changed, gone, newInCloud("docs/a - 1.txt")}, false},

		// rclone does not pair the spellings itself: any other than that of the
		// check stops the run.
		{"renamed and not changed here, looking alike", alike, []string{gone, renamed}, true},
		{"renamed and not changed here, paired by rclone", listed, []string{gone, renamed}, false},
		{"folder renamed", alike, []string{line("- Path2    File was deleted          - docs"), newInCloud("DOCS")}, true},
		{"renamed here", alike, []string{line("- Path1    File was deleted          - docs/a - 1.txt"), line("- Path1    File is new    - Docs/A - 1.txt")}, true},
		{"changed under the listed spelling", alike, []string{changed, line("- Path2    File changed: time (newer)    - docs/a - 1.txt")}, false},
		{"back under the listed spelling", alike, []string{gone, newInCloud("docs/a - 1.txt")}, false},
		{"a name that was not listed", alike, []string{newInCloud("Other.txt")}, false},
		{"only deleted under another spelling", alike, []string{line("- Path2    File was deleted          - Docs/A - 1.txt")}, false},
		// rclone quotes a name with a character that does not print.
		{"a quoted name, renamed", alike, []string{newInCloud(`"A\u202fb.txt"`)}, true},
		{"a quoted name, as listed", alike, []string{newInCloud(`"a\u202fb.txt"`)}, false},
	} {
		for _, blind := range []bool{true, false} {
			old := engine.CaseBlind
			engine.CaseBlind = blind
			t.Cleanup(func() { engine.CaseBlind = old })
			f := newFake(t, scenario{Lines: c.lines, Names: listedJSON(t, c.names)})
			f.runner.FoldsCapitals = func(string) bool { return true }
			res := f.sync(context.Background())
			engine.CaseBlind = old
			stopped := res.Outcome == engine.DuplicateNames && res.Recheck && res.Message == appearedInSync
			if want := c.stops && blind; stopped != want {
				t.Errorf("%s (capitals folded: %v): %v %q", c.name, blind, res.Outcome, res.Message)
			}
		}
	}
}

// Where the cloud keeps both spellings, rules leave the other one out of the run
// and it goes on.
func TestRunWithRulesForOtherSpellingsIsNotStopped(t *testing.T) {
	caseBlind(t)
	f := newFake(t, scenario{Names: listedJSON(t, []string{"docs/", "\u0130.txt", "i.txt"}),
		Lines: []string{`{"level":"info","msg":"- Path2    File is new    - DOCS"}`}})
	if res := f.sync(context.Background()); res.Outcome != engine.OK {
		t.Errorf("%v %q", res.Outcome, res.Message)
	}
}

// A remote of the user's own, such as Dropbox, is known to take any capitals by
// what rclone says about it.
func TestRunStopsOnACloudThatRcloneSaysTakesAnyCapitals(t *testing.T) {
	caseBlind(t)
	f := newFake(t, scenario{Folds: true, Names: listedJSON(t, []string{"docs/", "\u0130.txt", "i.txt"}),
		Lines: []string{`{"level":"info","msg":"- Path2    File is new    - DOCS"}`}})
	f.runner.FoldsCapitals = func(string) bool { return false }
	if res := f.sync(context.Background()); res.Outcome != engine.DuplicateNames || res.Message != appearedInSync {
		t.Errorf("%v %q", res.Outcome, res.Message)
	}
}

// listedJSON is what rclone lsjson writes for names, a folder as "dir/".
func listedJSON(t *testing.T, names []string) string {
	t.Helper()
	type item struct {
		Path  string
		IsDir bool
	}
	list := []item{}
	for _, n := range names {
		dir, isDir := strings.CutSuffix(n, "/")
		list = append(list, item{dir, isDir})
	}
	b, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A folder that Windows was told to keep capitals apart in can hold two files
// that the cloud does not have yet: neither spelling has just appeared.
func TestRenamesTakeEverySpellingOfTheCheck(t *testing.T) {
	r := renames{checked: listedAs([]Entry{{Name: "a.txt"}, {Name: "A.txt"}}, []Entry{{Name: "a.txt"}})}
	for _, name := range []string{"a.txt", "A.txt"} {
		if r.overwrites("- Path1    File is new    - " + name) {
			t.Errorf("%s, listed by the check, stops the run", name)
		}
	}
	if !r.overwrites("- Path2    File is new    - a.TXT") {
		t.Error("a new spelling does not stop the run")
	}
}

// The stop reads rclone's own words. The tests use the rclone that CloudFerry
// carries: one that words its list of changes differently fails here.
func TestRealStopLines(t *testing.T) {
	rename := func(e *realEnv, from, to string) {
		if err := os.Rename(filepath.Join(e.remote, from), filepath.Join(e.remote, to)); err != nil {
			e.t.Fatal(err)
		}
	}
	// A pair that looks alike to rclone keeps it from pairing two spellings, and
	// on a cloud that takes any capitals no rule leaves a spelling out.
	alike := func(e *realEnv) {
		e.write(e.local, "\u0130.txt", "dotted")
		e.write(e.local, "i.txt", "plain")
		e.runner.FoldsCapitals = func(string) bool { return true }
	}
	for _, c := range []struct {
		name  string
		files func(*realEnv) // further files of the link
		here  bool           // a.txt changes on this computer before the run
		gap   func(*realEnv)
	}{
		{name: "renamed", here: true, gap: func(e *realEnv) {
			rename(e, "a.txt", "A.txt")
			e.write(e.remote, "A.txt", "theirs")
		}},
		{name: "new", here: true, gap: func(e *realEnv) {
			e.write(e.local, "b.txt", "mine")
			e.write(e.remote, "B.txt", "theirs")
		}},
		{name: "renamed only, looking alike", files: alike, gap: func(e *realEnv) { rename(e, "a.txt", "A.txt") }},
		{name: "folder renamed, looking alike", files: func(e *realEnv) {
			alike(e)
			e.write(e.local, "docs/x.txt", "x")
		}, gap: func(e *realEnv) { rename(e, "docs", "DOCS") }},
		{name: "empty folder renamed, looking alike", files: func(e *realEnv) {
			alike(e)
			if err := os.Mkdir(filepath.Join(e.local, "docs"), 0o755); err != nil {
				e.t.Fatal(err)
			}
		}, gap: func(e *realEnv) { rename(e, "docs", "DOCS") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			caseBlind(t)
			e := newReal(t)
			e.write(e.local, "a.txt", "old")
			if c.files != nil {
				c.files(e)
			}
			e.link()
			if c.here {
				e.write(e.local, "a.txt", "mine")
			}
			gapped := false
			e.runner.afterCheck = func() { c.gap(e); gapped = true }
			res := e.sync(false)
			if !gapped || res.Outcome != engine.DuplicateNames || !res.Recheck || res.Message != appearedInSync {
				t.Errorf("gap %v: %v %q", gapped, res.Outcome, res.Message)
			}
		})
	}
}

// Only names that the two sides spell apart stop a run before it starts: not two
// that one side alone holds, and not a name that the cloud lists twice.
func TestSpelledApart(t *testing.T) {
	for _, c := range []struct {
		name        string
		here, cloud []Entry
		apart       bool
	}{
		{"alike", listed("docs/", "docs/a.txt"), listed("docs/", "docs/a.txt"), false},
		{"a file", listed("A.txt"), listed("a.txt"), true},
		{"a folder", listed("Docs/", "Docs/a.txt"), listed("docs/", "docs/a.txt"), true},
		{"two here only", listed("a.txt", "A.txt"), nil, false},
		{"two in the cloud only", nil, listed("a.txt", "A.txt"), false},
		{"one side only", listed("a.txt"), listed("b.txt"), false},
		{"listed twice in the cloud", listed("a.txt"), listed("a.txt", "a.txt"), false},
		{"both on both", listed("a.txt", "A.txt"), listed("A.txt", "a.txt"), false},
		{"a second spelling here", listed("a.txt", "A.txt"), listed("a.txt"), true},
	} {
		if got := spelledApart(c.here, c.cloud); got != c.apart {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// A file of this computer that is renamed by capitals after the cloud was listed
// and before this computer is has both spellings among those of the check: no
// line of bisync would stop the run, so it must not start.
func TestRealRunStopsOnACapitalsChangeBetweenTheListings(t *testing.T) {
	caseBlind(t)
	e := newReal(t)
	e.write(e.local, "a.txt", "old")
	// A pair that looks alike to rclone keeps it from pairing two spellings, and
	// on a cloud that takes any capitals no rule leaves a spelling out.
	e.write(e.local, "\u0130.txt", "dotted")
	e.write(e.local, "i.txt", "plain")
	e.runner.FoldsCapitals = func(string) bool { return true }
	e.link()
	dir := t.TempDir()
	b, err := json.Marshal(renaming{Rclone: e.rclone, Listed: e.local,
		From: filepath.Join(e.local, "a.txt"), To: filepath.Join(e.local, "A.txt")})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "renaming.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	e.runner.RclonePath = testutil.SelfAs(t, dir, "renaming")
	res := e.sync(false)
	if res.Outcome != engine.DuplicateNames || !res.Recheck || res.Message != appearedInSync {
		t.Errorf("%v %q", res.Outcome, res.Message)
	}
	entries, err := os.ReadDir(e.remote)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, x := range entries {
		names = append(names, x.Name())
	}
	if !slices.Contains(names, "a.txt") || slices.Contains(names, "A.txt") {
		t.Errorf("the stopped run changed the cloud: %v", names)
	}
}
