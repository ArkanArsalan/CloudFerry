package rclonecmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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

// put writes files (slash paths, "dir/" for an empty folder) under root.
func put(t *testing.T, root string, paths ...string) {
	t.Helper()
	for _, p := range paths {
		full := filepath.Join(root, filepath.FromSlash(p))
		dir := filepath.Dir(full)
		if strings.HasSuffix(p, "/") {
			dir = full
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(p, "/") {
			if err := os.WriteFile(full, []byte(p), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// listed is a cloud listing of files and of folders ("dir/").
func listed(paths ...string) []Entry {
	var out []Entry
	for _, p := range paths {
		out = append(out, Entry{Name: strings.TrimSuffix(p, "/"), IsDir: strings.HasSuffix(p, "/")})
	}
	return out
}

func TestNameProblem(t *testing.T) {
	for _, c := range []struct {
		name  string
		local []string
		cloud []string
		want  []string // parts of the message; none: no problem
	}{
		{name: "same names", local: []string{"a.txt", "Docs/b.txt"}, cloud: []string{"a.txt", "Docs/", "Docs/b.txt", "new.txt", "New/", "New/c"}},
		{name: "two cloud files", cloud: []string{"Report.txt", "report.txt"}, want: []string{"in the cloud", `"Report.txt" and "report.txt"`, `"l"`}},
		{name: "two cloud folders", cloud: []string{"Photos/", "Photos/a", "photos/", "photos/b"}, want: []string{"in the cloud", `"Photos" and "photos"`}},
		{name: "a file and a folder", cloud: []string{"X/", "x"}, want: []string{`"X" and "x"`}},
		{name: "deep", local: []string{"x/y/keep"}, cloud: []string{"x/", "x/y/", "x/y/keep", "x/y/A", "x/y/a"}, want: []string{`"l/x/y"`, `"A" and "a"`}},
		{name: "names that differ only as Windows writes them", cloud: []string{"q?", "Q?"}, want: []string{`"Q?" and "q?"`}},
		{name: "a look-alike is another name", cloud: []string{"q?", "q？"}},
		{name: "a file spelled apart", local: []string{"Docs/a.txt"}, cloud: []string{"Docs/", "Docs/A.txt"}, want: []string{`"a.txt" on this computer and "A.txt" in the cloud`, `"l/Docs"`, "Give both the same spelling"}},
		{name: "a folder spelled apart", local: []string{"Sub/x"}, cloud: []string{"SUB/", "SUB/x"}, want: []string{`"Sub" on this computer and "SUB" in the cloud`}},
		{name: "an empty folder spelled apart", local: []string{"Sub/"}, cloud: []string{"sub/"}, want: []string{`"Sub" on this computer and "sub" in the cloud`}},
		{name: "as Windows writes it", local: []string{"a？b.txt"}, cloud: []string{"a?b.txt"}},
		{name: "as Windows writes it, spelled apart", local: []string{"A？b.txt"}, cloud: []string{"a?b.txt"}, want: []string{`"A？b.txt" on this computer and "a?b.txt"`}},
		{name: "a short name not yet there", cloud: []string{"Long Report Name.txt", "LONGRE~1.TXT"}, want: []string{`Windows can give "Long Report Name.txt" the short name "LONGRE~1.TXT"`, "Rename \"LONGRE~1.TXT\""}},
		{name: "a short name alone", cloud: []string{"LONGRE~1.TXT", "Short.txt"}},
		{name: "a shortcut spelled apart", local: []string{"my music/"}, cloud: []string{"My Music/", "My Music/x"}, want: []string{`Windows opens "My Music" in the cloud as the Windows shortcut "my music"`, `Rename "My Music" in the cloud`}},
		{name: "a file here, a folder in the cloud", local: []string{"Notes"}, cloud: []string{"notes/", "notes/x"}, want: []string{`"Notes" on this computer and "notes" in the cloud`, "one a file and one a folder. Rename one"}},
		{name: "a folder here, a file in the cloud", local: []string{"Notes/"}, cloud: []string{"notes"}, want: []string{"one a file and one a folder. Rename one"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			local := filepath.Join(t.TempDir(), "l")
			put(t, local, c.local...)
			if len(c.local) == 0 {
				put(t, local, "./")
			}
			why, _, err := nameProblem(local, listed(c.cloud...), []string{"My Music"})
			if err != nil {
				t.Fatal(err)
			}
			if len(c.want) == 0 {
				if why != "" {
					t.Fatalf("stopped: %s", why)
				}
				return
			}
			for _, w := range c.want {
				if !strings.Contains(why, w) {
					t.Errorf("message %q has no %q", why, w)
				}
			}
			if !strings.HasPrefix(why, "two items with the same name") || !strings.HasSuffix(why, ";") {
				t.Errorf("the app cannot read %q", why)
			}
		})
	}
}

func TestNameProblemKeepsTheItemsBothSidesHave(t *testing.T) {
	local := t.TempDir()
	put(t, local, "Docs/a.txt", "Docs/only-here", "Empty/")
	_, found, err := nameProblem(local, listed("Docs/", "Docs/a.txt", "Docs/cloud", "Empty/", "Gone/", "Gone/b"), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range found.both {
		got = append(got, p)
	}
	slices.Sort(got)
	if want := []string{"Docs", "Docs/a.txt", "Empty"}; !slices.Equal(got, want) {
		t.Errorf("both = %v, want %v", got, want)
	}
}

// opens makes the path under local open another item, as a short name does on
// Windows: no entry of the folder has the name, but the path exists.
func opens(t *testing.T, local, path, long string) {
	t.Helper()
	oldStat, oldLong := lstat, longName
	t.Cleanup(func() { lstat, longName = oldStat, oldLong })
	at := literalPath(filepath.Join(local, path))
	lstat = func(p string) (os.FileInfo, error) {
		if p == at {
			return oldStat(local)
		}
		return oldStat(p)
	}
	longName = func(p string) string {
		if p == at {
			return long
		}
		return ""
	}
}

func TestNameProblemShortNames(t *testing.T) {
	for _, c := range []struct{ name, long, want string }{
		{"a folder", "Long Folder Name", `"LONGFO~1" in the cloud as "Long Folder Name" on this computer`},
		{"a shortcut of Windows", "My Music", `as the Windows shortcut "My Music", which CloudFerry leaves out`},
		{"a name that cannot be told", "", "as another item of this computer"},
	} {
		t.Run(c.name, func(t *testing.T) {
			local := t.TempDir()
			short := "LONGFO~1"
			opens(t, local, short, c.long)
			why, _, err := nameProblem(local, listed(short+"/", short+"/song.txt"), []string{"my music"})
			if err != nil || !strings.Contains(why, c.want) || !strings.Contains(why, "Rename \"LONGFO~1\" in the cloud") {
				t.Errorf("%q, %v", why, err)
			}
		})
	}
}

func TestShortOf(t *testing.T) {
	for _, c := range []struct {
		short, long string
		want        bool
	}{
		{"LONGFO~1", "Long Folder Name", true},
		{"longfo~12", "Long Folder Name", false}, // more than eight characters
		{"LONGF~12", "Long Folder Name", false},  // NTFS cuts to five here, which the start does not match
		{"MYMUSI~1", "My Music", true},
		{"LONGRE~1.TXT", "Long Report Name.txtx", true},
		{"LONGRE~1.DOC", "Long Report Name.txt", false},
		{"GITIGN~1", ".gitignore", true},
		{"A_B~1.TXT", "a+b.c.txt", false},
		{"ABCDEF~1", "a.b.c.defghij.txt", false},
		{"ABCDEF~1.TXT", "a.b.c.defghij.txt", true},
		{"LO1A2B~1", "Long Folder Name", true}, // after four collisions: two characters and a hash
		{"LOXYZW~1", "Long Folder Name", false},
		{"REPORT~1.TXT", "report.txt", false}, // fits 8.3: no short name
		{"Short.txt", "Long Folder Name", false},
	} {
		if got := shortOf(c.short, c.long); got != c.want {
			t.Errorf("shortOf(%q, %q) = %v, want %v", c.short, c.long, got, c.want)
		}
	}
}

const listing = `# bisync listing v1 from 2027-01-01T00:00:00.000000000+0000
d       -1 - - 2027-01-01T00:00:00.000000000+0000 "Sub"
-        2 - - 2027-01-01T00:00:00.000000000+0000 "Sub/a.txt"
-        2 - - 2027-01-01T00:00:00.000000000+0000 "Sub/gone.txt"
-        2 - - 2027-01-01T00:00:00.000000000+0000 "b.txt"
-        2 - - 2027-01-01T00:00:00.000000000+0000 "c.txt"
-        2 - - 2027-01-01T00:00:00.000000000+0000 "C.txt"
`

func TestRespell(t *testing.T) {
	work := t.TempDir()
	for _, f := range []string{"x.path1.lst", "x.path2.lst", "x.path1.lst-old", "x.path1.lst-err"} {
		put(t, work, f)
		if err := os.WriteFile(filepath.Join(work, f), []byte(listing), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	now := map[string]string{}
	for _, p := range []string{"SUB", "SUB/A.TXT", "B.txt", "C.txt"} {
		now[engine.FoldName(p)] = p
	}
	respell(work, now)
	want := strings.NewReplacer(`"Sub"`, `"SUB"`, `"Sub/a.txt"`, `"SUB/A.TXT"`, `"Sub/gone.txt"`, `"SUB/gone.txt"`,
		`"b.txt"`, `"B.txt"`).Replace(listing) // c.txt stays: C.txt is taken
	for f, want := range map[string]string{"x.path1.lst": want, "x.path2.lst": want, "x.path1.lst-old": want, "x.path1.lst-err": listing} {
		if got, _ := os.ReadFile(filepath.Join(work, f)); string(got) != want {
			t.Errorf("%s:\n%s\nwant\n%s", f, got, want)
		}
	}
}

// A listing of the cloud that fails stops the run as that failure; bisync never
// starts.
func TestListingFailureStopsTheRun(t *testing.T) {
	caseBlind(t)
	calls := filepath.Join(t.TempDir(), "calls")
	e := newFake(t, scenario{CallsLog: calls, NamesPlay: true, Exit: 1, Lines: []string{
		`{"level":"error","msg":"error listing: Get \"https://example.invalid\": dial tcp: lookup example.invalid: no such host"}`,
	}})
	res := e.sync(context.Background())
	if res.Outcome != engine.Offline || res.Log == nil {
		t.Errorf("outcome %v %q", res.Outcome, res.Message)
	}
	got, err := os.ReadFile(calls)
	if err != nil || !strings.Contains(string(got), "lsjson") || strings.Contains(string(got), "bisync") {
		t.Errorf("calls:\n%s%v", got, err)
	}
}

// bisync is told to take capitals for nothing only where that makes no two
// items one: D-024 (2) keeps the flag off everywhere else.
func TestIgnoreCapitalsOnlyWhereNothingBecomesOne(t *testing.T) {
	for _, c := range []struct {
		name  string
		local []string
		cloud string
		want  bool
	}{
		{name: "plain names", local: []string{"a.txt", "Docs/b.txt"}, cloud: `[{"Path":"a.txt"},{"Path":"Docs","IsDir":true},{"Path":"Docs/b.txt"}]`, want: true},
		{name: "a file and a folder of one name", local: nil, cloud: `[{"Path":"x"},{"Path":"x","IsDir":true}]`, want: true},
		// rclone folds İ to i, Windows keeps them apart.
		{name: "letters that only rclone takes for one", local: []string{"i.txt"}, cloud: `[{"Path":"İ.txt"}]`},
		{name: "two such letters here", local: []string{"Docs/k", "Docs/\u212a"}, cloud: `[{"Path":"Docs","IsDir":true}]`},
		{name: "one name twice in the cloud", cloud: `[{"Path":"a.txt"},{"Path":"a.txt"}]`},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, windows := range []bool{true, false} {
				if windows {
					caseBlind(t)
				} else {
					engine.CaseBlind = false
				}
				e := newFake(t, scenario{Names: c.cloud})
				put(t, e.req.Local, c.local...)
				e.sync(context.Background())
				args, _ := e.dumped()
				if got := slices.Contains(args, ignoreCapitals); got != (c.want && windows) || args[0] != "bisync" {
					t.Errorf("windows %v: flag %v in %q", windows, got, args)
				}
			}
		})
	}
}

// A duplicate that rclone meets although the check saw none has just appeared:
// rclone is killed there, before it writes.
func TestSecondSpellingDuringTheRunStopsIt(t *testing.T) {
	line := `{"level":"notice","msg":"Duplicate object found in destination - ignoring","object":"A.txt","objectType":"*drive.Object"}`
	t.Run("killed", func(t *testing.T) {
		caseBlind(t)
		e := newFake(t, scenario{Names: `[{"Path":"a.txt"}]`, Lines: []string{line}, SleepMs: 60000})
		start := time.Now()
		res := e.sync(context.Background())
		if res.Outcome != engine.DuplicateNames || res.Message != appearedInSync || !res.Recheck {
			t.Errorf("%v %v %q", res.Outcome, res.Recheck, res.Message)
		}
		if took := time.Since(start); took > 30*time.Second {
			t.Errorf("rclone ran on for %v", took)
		}
	})
	// Where the check saw two items of one name, rclone runs to its end as before.
	t.Run("not killed", func(t *testing.T) {
		caseBlind(t)
		e := newFake(t, scenario{Names: `[{"Path":"a.txt"},{"Path":"a.txt"}]`, Lines: []string{line}})
		res := e.sync(context.Background())
		if res.Outcome != engine.DuplicateNames || res.Message == appearedInSync || res.Recheck || res.ExitCode != 0 {
			t.Errorf("%v %v %d %q", res.Outcome, res.Recheck, res.ExitCode, res.Message)
		}
	})
}

// The listing is the first call of a run on Windows: a missing rclone blocks
// the pair there as it does elsewhere.
func TestMissingRcloneCannotRun(t *testing.T) {
	caseBlind(t)
	e := newFake(t, scenario{})
	e.runner.RclonePath = filepath.Join(t.TempDir(), "rclone")
	if _, err := e.runner.Sync(context.Background(), e.req); !errors.Is(err, engine.ErrCannotRun) {
		t.Errorf("err %v", err)
	}
}

func TestHeldFiles(t *testing.T) {
	local, work := t.TempDir(), t.TempDir()
	// What this computer had and the cloud had at the last run, and what the
	// cloud has now, each as how many bytes it is off from the file here.
	const gone = -1
	files := map[string]struct{ local, cloud, now int }{
		"same":               {0, 0, 0},
		"cloud-changed":      {0, 0, 1},
		"both-changed":       {1, 1, 2},
		"here-changed":       {1, 1, 1},
		"gone-there":         {0, 0, gone},
		"gone-there-changed": {1, 0, gone},
		"noted":              {0, 0, 0},
	}
	var before1, before2 strings.Builder
	var cloud []Entry
	for name, f := range files {
		put(t, local, name)
		fi, err := os.Stat(filepath.Join(local, name))
		if err != nil {
			t.Fatal(err)
		}
		line := func(off int) string {
			return "-        " + itoa(int(fi.Size())+off) + " - - " + fi.ModTime().Format("2006-01-02T15:04:05.000000000-0700") + ` "` + name + `"` + "\n"
		}
		before1.WriteString(line(f.local))
		before2.WriteString(line(f.cloud))
		if f.now != gone {
			cloud = append(cloud, Entry{Name: name, Size: fi.Size() + int64(f.now), ModTime: fi.ModTime()})
		}
	}
	put(t, local, "new-here")
	for f, content := range map[string]string{"x.path1.lst": before1.String(), "x.path2.lst": before2.String()} {
		if err := os.WriteFile(filepath.Join(work, f), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	noteHeld(work, []string{"noted", "not-there"})
	old := fileInUse
	t.Cleanup(func() { fileInUse = old })
	var asked []string
	fileInUse = func(path string, replace bool) bool {
		name := filepath.Base(path)
		if replace {
			name += " (replace)"
		}
		asked = append(asked, name)
		return true
	}
	held := heldFiles(local, work, cloud)
	slices.Sort(asked)
	want := []string{"both-changed (replace)", "cloud-changed (replace)", "gone-there (replace)", "gone-there-changed", "here-changed", "noted"}
	if !slices.Equal(asked, want) {
		t.Errorf("looked at %v, want %v", asked, want)
	}
	if want := []string{"both-changed", "cloud-changed", "gone-there", "gone-there-changed", "here-changed", "noted"}; !slices.Equal(held, want) {
		t.Errorf("held %v, want %v", held, want)
	}
}

func TestHeldByLink(t *testing.T) {
	local := t.TempDir()
	put(t, local, "theirs-wins", "ours-wins", "renamed", "new-here")
	old := fileInUse
	t.Cleanup(func() { fileInUse = old })
	var asked []string
	fileInUse = func(path string, replace bool) bool {
		if replace {
			asked = append(asked, filepath.Base(path)+" (replace)")
		} else {
			asked = append(asked, filepath.Base(path))
		}
		return replace
	}
	held := heldByLink(local, engine.Preview{
		Replaced:     []engine.Replace{{Path: "theirs-wins", Newer: engine.SideCloud}, {Path: "ours-wins", Newer: engine.SideLocal}},
		LocalRenames: map[string]string{"renamed": "renamed.local-copy"},
		OnlyLocal:    []string{"new-here", "gone"},
	})
	slices.Sort(asked)
	if want := []string{"new-here", "ours-wins", "renamed (replace)", "theirs-wins (replace)"}; !slices.Equal(asked, want) {
		t.Errorf("looked at %v, want %v", asked, want)
	}
	if want := []string{"renamed", "theirs-wins"}; !slices.Equal(held, want) {
		t.Errorf("held %v, want %v", held, want)
	}
}

func TestHeldMessage(t *testing.T) {
	for _, c := range []struct {
		names []string
		want  string
	}{
		{nil, "a file is open in another program, so nothing was synced. Close it;"},
		{[]string{"a"}, `"a" is open in another program, so nothing was synced. Close it;`},
		{[]string{"a", "b"}, `"a", "b" are open in another program, so nothing was synced. Close them;`},
		{[]string{"a", "b", "c", "d", "e"}, `"a", "b", "c" and 2 more files are open in another program, so nothing was synced. Close them;`},
	} {
		if got := heldMessage(c.names, nothingSynced, triesAgain); !strings.HasPrefix(got, c.want) || !strings.HasSuffix(got, "CloudFerry tries again by itself.") {
			t.Errorf("%v: %q", c.names, got)
		}
	}
	want := `"a" is open in another program, so the sync stopped part way. Close it and try again.`
	if got := heldMessage([]string{"a"}, stoppedMidway, linkAgain); got != want {
		t.Errorf("%q", got)
	}
}

// A new copy that a first link makes of a file never takes a name that is the
// same as another on this system.
func TestPlanRenamesTellsNamesApartAsTheSystem(t *testing.T) {
	caseBlind(t)
	c := compareResult{differ: []string{"a.txt"}, onlyRemote: []string{"A.local-copy.txt"}}
	var p engine.Preview
	c.fill(&p, t.TempDir(), true)
	if got := p.LocalRenames["a.txt"]; got != "a.local-copy-2.txt" {
		t.Errorf("renamed to %q", got)
	}
}
