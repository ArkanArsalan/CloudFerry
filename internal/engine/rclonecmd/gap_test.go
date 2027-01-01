package rclonecmd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestKeptOut(t *testing.T) {
	local := t.TempDir()
	put(t, local, "a.txt", "Docs/b.txt", "Docs/secret.txt", "private/x.txt", "private/sub/y.txt", "desktop.ini", "empty/")
	here := []string{"a.txt", "Docs/", "Docs/b.txt"}
	// rclone also lists the folders inside an ignored folder, without their files.
	folders := append(slices.Clone(here), "private/", "private/sub/", "empty/")
	for _, c := range []struct {
		name  string
		here  []string
		cloud []string
		want  []string
	}{
		{"what the filters keep out", here, []string{"new.txt"}, []string{"desktop.ini", "empty", "private", "Docs/secret.txt"}},
		// No path that a listing has is ruled out, in any spelling that a rule takes
		// for one, and no folder of such a path: the check stops on those that matter.
		{"listed paths stay", here, []string{"Docs/Secret.txt", "private/y.txt"}, []string{"desktop.ini", "empty"}},
		{"a letter that only Go takes for s", here, []string{"Docs/ſecret.txt"}, []string{"desktop.ini", "empty", "private"}},
		// An ignored folder can hold very many files: it is ruled out as one.
		{"a folder with no file of either side", folders, []string{"new.txt", "private/"}, []string{"desktop.ini", "Docs/secret.txt", "private"}},
		{"a folder with a file of the cloud", folders, []string{"private/", "private/c.txt"}, []string{"desktop.ini", "Docs/secret.txt", "private/x.txt", "private/sub"}},
		{"a file of the cloud under the name of a folder", folders, []string{"private"}, []string{"desktop.ini", "Docs/secret.txt", "private/x.txt", "private/sub"}},
	} {
		got, err := keptOut(local, listed(c.here...), listed(c.cloud...))
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, %v, want %q", c.name, got, err, c.want)
		}
	}
}

// rclone reads the rules as they are meant. A name of the shape of a short one
// is left out, as a file or as a folder, unless a side has that very path; the
// paths kept out are left out in any spelling; nothing else is.
func TestRealGapRules(t *testing.T) {
	e := newReal(t)
	dir := t.TempDir()
	put(t, dir,
		"LONGRE~1.TXT", "longre~2.txt", "LONGFO~1/in.txt", "deep/LO1A2B~1/in.txt", "MYMUSI~1/song.txt", "A~1",
		"draft~1.doc", "Photos~2/old.jpg", "Photos~2/new~1.jpg", "sub/kept~1",
		"report~1 final.txt", "a~1.jpeg", "~$lock.docx", "file~", "abcdefg~1.txt", "x.txt~1",
		"SECRET.TXT", "Private/notes.txt", "we}}ird [1] (x){y}.txt", "end}", "a+b^$.#;.txt", "éNDE.TXT",
		"aab.txt", "sub/end}", "kept.txt")
	here := listed("draft~1.doc", "Photos~2/", "Photos~2/old.jpg")
	cloud := listed("sub/", "sub/kept~1")
	kept := []string{"Private", "a+b^$.#;.txt", "end}", "secret.txt", "we}}ird [1] (x){y}.txt", "Énde.txt"}
	want := []string{"draft~1.doc", "Photos~2/old.jpg", "sub/kept~1",
		"report~1 final.txt", "a~1.jpeg", "~$lock.docx", "file~", "abcdefg~1.txt", "x.txt~1",
		"aab.txt", "sub/end}", "kept.txt"}
	// Many paths take several lines of rules.
	for i := range 2000 {
		kept = append(kept, fmt.Sprintf("many/a long name %04d.txt", i))
	}
	put(t, dir, "many/A LONG NAME 0000.txt", "many/a long name 1999.txt", "many/a long name 2000.txt")
	want = append(want, "many/a long name 2000.txt")
	rules := gapRules(here, cloud, kept)
	if n := strings.Count(rules, "\n"); n < 8 {
		t.Errorf("%d lines: the names do not share out", n)
	}
	for _, line := range strings.Split(rules, "\n") {
		if len(line) >= 64<<10 {
			t.Errorf("a line of %d bytes", len(line))
		}
	}
	file, err := tempRules(rules)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(file)
	out, errOut, exit, err := e.runner.rcloneRun(context.Background(), "lsf", "-R", "--files-only", "--filter-from", file, dir)
	if err != nil || exit != 0 {
		t.Fatalf("exit %d: %v %s", exit, err, errOut)
	}
	got := strings.Split(strings.TrimSpace(strings.ReplaceAll(out, "\r", "")), "\n")
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("left:\n%q\nwant\n%q", got, want)
	}
}

// A run on Windows gets the rules in a file that is gone once it has ended.
func TestRunGetsTheRules(t *testing.T) {
	caseBlind(t)
	e := newFake(t, scenario{})
	e.sync(context.Background())
	args, _ := e.dumped()
	i := slices.Index(args, "--filter-from")
	if i < 0 {
		t.Fatalf("no rules: %v", args)
	}
	if _, err := os.Stat(args[i+1]); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the file of the rules stays: %v", err)
	}
}

// Where rclone may not ignore capitals, the other spellings of the listed paths
// are left out, except on a cloud that can hold only one of them.
func TestRealGapArgsWhereTheCloudFoldsCapitals(t *testing.T) {
	e := newReal(t)
	e.write(e.local, "İ.txt", "a")
	e.write(e.local, "i.txt", "b")
	// A folder that keeps capitals apart: on Windows rclone takes it not to.
	dest := ":local,case_sensitive=true:" + e.remote
	for _, folds := range []bool{false, true} {
		e.runner.FoldsCapitals = func(string) bool { return folds }
		args, _, done, stop, err := e.runner.gapArgs(context.Background(), e.local, e.filters, &nameReport{plain: true, dest: dest})
		if err != nil || stop != nil || slices.Contains(args, ignoreCapitals) {
			t.Fatalf("folds %v: %v %v %v", folds, args, stop, err)
		}
		rules, err := os.ReadFile(args[slices.Index(args, "--filter-from")+1])
		done()
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(rules), `(?i)i\.txt`); got == folds {
			t.Errorf("folds %v: %s", folds, rules)
		}
	}
}

// What rclone says of a cloud decides where FoldsCapitals does not know it.
func TestRealFoldsCapitalsAsRcloneSays(t *testing.T) {
	e := newReal(t)
	// A plain folder is one or the other by the system, so both are said.
	for dest, want := range map[string]bool{":local,case_sensitive=true:" + e.remote: false, ":local,case_insensitive=true:" + e.remote: true} {
		folds, stop, err := e.runner.foldsCapitals(context.Background(), dest)
		if folds != want || stop != nil || err != nil {
			t.Errorf("%s: %v %v %v", dest, folds, stop, err)
		}
	}
}
