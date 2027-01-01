package rclonecmd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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

// A run without ignoreCapitals leaves out what appears under another spelling of
// a listed path, and nothing else: no listed path, no new path under the spelling
// of a listed folder, and nothing that the rules before leave out comes back.
func TestRealSpellingRules(t *testing.T) {
	e := newReal(t)
	dir := t.TempDir()
	kelvin := "\u212a" // folds to "k" for a rule, not on NTFS
	listedFiles := []string{"report.txt", "dup.txt", "\u00e9.txt", "e\u0301.txt", "\u0130.txt", "i.txt",
		"docs/x.txt", "docs/a/y.txt", "docs/my~1.txt", "k/z.txt", kelvin + "/w.txt", "end}/in.txt", "a{{b}}.txt",
		"new\u240aline.txt", "we[i]rd (1)+^$.#;|*?.txt"}
	var here []Entry
	for _, p := range listedFiles {
		here = append(here, Entry{Name: p})
	}
	for _, d := range []string{"docs", "docs/a", "k", kelvin, "end}", "Photos"} {
		here = append(here, Entry{Name: d, IsDir: true})
	}
	// The cloud lists one file twice, as Google Drive can.
	cloud := []Entry{{Name: "dup.txt"}, {Name: "dup.txt"}}
	stays := []string{"report.txt.bak", "new.txt", "newdir/new.txt", "docs/new.txt", "docs/a/new.txt",
		"docs/newdir/new.txt", "Photos/new.jpg", "k/new.txt", kelvin + "/new.txt"}
	left := []string{"Report.txt", "REPORT.TXT/in.txt", "Dup.txt", "DOCS/new.txt", "DOCS/x.txt", "Docs/a/y.txt",
		"docs/A/new.txt", "docs/X.txt", "dOcs", "I.TXT", "K/new.txt", "END}/in.txt", "A{{B}}.txt", "New\u240aline.txt",
		"WE[I]RD (1)+^$.#;|*?.txt", "photos/new.jpg", "docs/x.tmp", "docs/secret/f", "docs/LONGFO~1", "Docs2/LONGFO~1"}
	// On the disk the name has a line break, which rclone lists as U+240A.
	for _, p := range slices.Concat(listedFiles, stays, left) {
		put(t, dir, strings.ReplaceAll(p, "\u240a", "\n"))
	}
	filters := filepath.Join(t.TempDir(), "filters.txt")
	if err := os.WriteFile(filters, []byte("- *.tmp\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := tempRules(gapRules(here, cloud, []string{"docs/secret"}) + spellingRules(here, cloud))
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(file)
	out, errOut, exit, err := e.runner.rcloneRun(context.Background(), "lsjson", "-R", "--files-only", "--no-mimetype",
		"--filter-from", filters, "--filter-from", file, dir)
	if err != nil || exit != 0 {
		t.Fatalf("exit %d: %v %s", exit, err, errOut)
	}
	list, err := decodeListing(out, true)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range list {
		got = append(got, f.Name)
	}
	want := slices.Concat(listedFiles, stays)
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
