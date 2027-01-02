package rclonecmd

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
		{"MY~FIL~1.TXT", "my~file long.txt", true}, // a "~" of the long name stays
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
	if err := respell(work, now); err != nil {
		t.Fatal(err)
	}
	want := strings.NewReplacer(`"Sub"`, `"SUB"`, `"Sub/a.txt"`, `"SUB/A.TXT"`, `"Sub/gone.txt"`, `"SUB/gone.txt"`,
		`"b.txt"`, `"B.txt"`).Replace(listing) // c.txt stays: C.txt is taken
	for f, want := range map[string]string{"x.path1.lst": want, "x.path2.lst": want, "x.path1.lst-old": want, "x.path1.lst-err": listing} {
		if got, _ := os.ReadFile(filepath.Join(work, f)); string(got) != want {
			t.Errorf("%s:\n%s\nwant\n%s", f, got, want)
		}
	}
}

// A listing that cannot take its new spelling stops the run: bisync never sees
// one side with the new spelling and the other with the old one. The next run
// rewrites what is left and goes on, with no copy and no delete.
func TestRealListingsRewrittenInPartWaitForTheRest(t *testing.T) {
	caseBlind(t)
	e := newReal(t)
	put(t, e.local, "Docs/1", "Docs/2", "Docs/3", "a.txt", "b.txt", "c.txt")
	e.link()
	e.want(e.sync(false), engine.OK)
	for _, root := range []string{e.local, e.remote} {
		for from, to := range map[string]string{"a.txt": "A.txt", "Docs": "DOCS"} {
			if err := os.Rename(filepath.Join(root, from), filepath.Join(root, to)); err != nil {
				t.Fatal(err)
			}
		}
	}
	before := snapshot(t, e.local, e.remote, e.trash)
	old := replaceListing
	t.Cleanup(func() { replaceListing = old })
	replaced := 0
	replaceListing = func(from, to string) error {
		if replaced > 0 {
			return errors.New("the listing is locked")
		}
		replaced++
		return old(from, to)
	}
	res := e.sync(false)
	e.want(res, engine.Retryable)
	if !strings.Contains(res.Message, "the listing is locked") || res.Copied != 0 || res.Deleted != 0 {
		t.Errorf("%q, copied %d deleted %d", res.Message, res.Copied, res.Deleted)
	}
	if after := snapshot(t, e.local, e.remote, e.trash); !slices.Equal(after, before) {
		t.Errorf("the stop changed files:\n%v\nwas\n%v", after, before)
	}
	if left, _ := filepath.Glob(filepath.Join(e.work, "*.cf-tmp")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	replaceListing = old
	res = e.sync(false)
	e.want(res, engine.OK)
	if res.Copied != 0 || res.Deleted != 0 {
		t.Errorf("copied %d deleted %d", res.Copied, res.Deleted)
	}
	e.want(e.sync(false), engine.OK)
	if after := snapshot(t, e.local, e.remote, e.trash); !slices.Equal(after, before) {
		t.Errorf("files changed:\n%v\nwas\n%v", after, before)
	}
}

// snapshot is every file, with its content, and folder under the roots.
func snapshot(t *testing.T, roots ...string) []string {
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
				out = append(out, line+"/")
				return nil
			}
			b, err := os.ReadFile(p)
			out = append(out, line+"="+string(b))
			return err
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) { // no trash folder: nothing in it
			t.Fatal(err)
		}
	}
	slices.Sort(out)
	return out
}

// A folder that is gone, in the cloud or here, ends the run the same way where
// capitals do not tell names apart as where they do: never as an empty folder.
func TestRealGoneFolderEndsTheRunAsElsewhere(t *testing.T) {
	for _, gone := range []string{"cloud", "local"} {
		t.Run(gone, func(t *testing.T) {
			var ends []string
			for _, blind := range []bool{false, true} {
				e := newReal(t)
				put(t, e.local, "a.txt", "b.txt")
				e.link()
				e.want(e.sync(false), engine.OK)
				old := engine.CaseBlind
				engine.CaseBlind = blind
				t.Cleanup(func() { engine.CaseBlind = old }) // also after a Fatal
				if err := os.RemoveAll(map[string]string{"cloud": e.remote, "local": e.local}[gone]); err != nil {
					t.Fatal(err)
				}
				res, err := e.runner.Sync(context.Background(), e.req(false))
				if err == nil && res.Outcome != engine.AccessCheckFailed {
					t.Errorf("%v %q", res.Outcome, res.Message)
				}
				engine.CaseBlind = old
				end := fmt.Sprintf("%v %q %v", res.Outcome, res.Message, err)
				dir := filepath.Dir(e.local) // each round has its own; %q doubles its backslashes
				quoted := strings.Trim(strconv.Quote(dir), `"`)
				ends = append(ends, strings.NewReplacer(quoted, "", dir, "", filepath.ToSlash(dir), "").Replace(end))
			}
			if ends[0] != ends[1] {
				t.Errorf("where capitals tell names apart: %s\nwhere they do not: %s", ends[0], ends[1])
			}
		})
	}
}

// A folder that holds only ignored files and folders is left out by one rule
// (keptOut). That deletes nothing: the folders made and removed in it go the
// same way as where no rule leaves them out.
func TestRealRuledOutFolderDeletesNothing(t *testing.T) {
	var ends [2][]string
	for i, blind := range []bool{false, true} {
		e := newReal(t)
		put(t, e.local, "a.txt", "out/x.tmp", "out/empty/", "out/deep/er/", "bare/sub/")
		e.link()
		old := engine.CaseBlind
		engine.CaseBlind = blind
		t.Cleanup(func() { engine.CaseBlind = old }) // also after a Fatal
		sync := func(step string) {
			t.Helper()
			for range 2 {
				res := e.sync(false)
				e.want(res, engine.OK)
			}
			ends[i] = append(ends[i], step+": "+strings.Join(snapshot(t, e.local, e.remote), " "))
		}
		sync("linked")
		if blind { // the rule is there
			here, _, _, err := e.runner.listNames(context.Background(), e.local, e.filters)
			if err != nil {
				t.Fatal(err)
			}
			if kept, err := keptOut(e.local, here, here); err != nil || !slices.Contains(kept, "out") || !slices.Contains(kept, "bare") {
				t.Fatalf("left out: %q %v", kept, err)
			}
		}
		put(t, e.local, "out/here/", "bare/here/")
		put(t, e.remote, "out/there/")
		sync("made")
		for _, p := range []string{filepath.Join(e.local, "out", "empty"), filepath.Join(e.remote, "out", "deep", "er"),
			filepath.Join(e.remote, "bare", "sub")} {
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
		}
		sync("removed")
		engine.CaseBlind = old
		want := []string{"0:.cloudferry-marker=m", "0:a.txt=a.txt", "0:bare/", "0:bare/here/", "0:out/", "0:out/deep/",
			"0:out/here/", "0:out/there/", "0:out/x.tmp=out/x.tmp", "1:.cloudferry-marker=m", "1:a.txt=a.txt", "1:bare/",
			"1:bare/here/", "1:out/", "1:out/deep/", "1:out/here/", "1:out/there/"}
		if got := snapshot(t, e.local, e.remote); !slices.Equal(got, want) {
			t.Errorf("left out %v:\n%q\nwant\n%q", blind, got, want)
		}
	}
	if !slices.Equal(ends[0], ends[1]) {
		t.Errorf("without the rules:\n%q\nwith them:\n%q", ends[0], ends[1])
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

// A run that also failed for another reason keeps its outcome and message: a
// held file does not hide it.
func TestOnlyAHeldFileIsReportedAsOne(t *testing.T) {
	old := patterns
	t.Cleanup(func() { patterns = old })
	patterns = append(slices.Clone(old), pattern{sig: sigInUse, text: "used by another program"})
	line := func(msg string) string { return `{"level":"error","object":"a.txt","msg":"` + msg + `"}` }
	held := []string{line("Failed to copy: failed to open source object: it is used by another program."),
		line("not deleting files as there were IO errors"), line("Failed to copy: context canceled")}
	const open = `"a.txt" is open in another program`
	for _, c := range []struct {
		name, also string
		held       bool // the held file is still the only cause
		want       engine.Outcome
		message    string
	}{
		{"nothing else", "", true, engine.Retryable, open},
		// rclone reports what its check of a conflict finds as an error.
		{"a checked conflict", "md5 differ", true, engine.Retryable, open},
		{"a checked conflict of other sizes", "sizes differ", true, engine.Retryable, open},
		{"no room in the cloud", "Failed to copy: the storage quota has been exceeded", false, engine.Fatal, "quota"},
		{"too many requests", "Error 403: userRateLimitExceeded", false, engine.Retryable, "Google is slowing things down"},
		{"signed out", "couldn't fetch token: invalid_grant", false, engine.AuthRequired, AuthRequiredMessage},
	} {
		t.Run(c.name, func(t *testing.T) {
			lines := held
			if c.also != "" {
				lines = append(slices.Clone(held), line(c.also))
			}
			res := newFake(t, scenario{Lines: lines, Exit: 7}).sync(context.Background())
			if res.Outcome != c.want || !strings.Contains(res.Message, c.message) || res.InUse != c.held {
				t.Errorf("%v %v %q", res.Outcome, res.InUse, res.Message)
			}
		})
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
