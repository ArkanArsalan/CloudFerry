//go:build unix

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
)

// windowsEncoding is what rclone's local backend uses on Windows.
const windowsEncoding = "Slash,Dot,LtGt,DoubleQuote,Colon,Question,Asterisk,Pipe,BackSlash,Ctl,RightSpace,RightPeriod,InvalidUtf8"

// engine.DiskName is checked against rclone itself: a disk that keeps every
// name gets the files as a Windows disk would.
func TestRealDiskName(t *testing.T) {
	e := newReal(t)
	// A literal ‛ is written twice: rclone cannot read back a single one.
	for _, n := range []string{
		"a.txt", `a<b>c:d"e`, `f?g*h|i\j`, "space ", "dot.", "...", " lead", ".lead", "tab\there",
		"x␠", "y．", "w＜＞：＂？＊｜＼／w", "quote‛‛d", "sym␀␁␟␡", "c\x01\x1f", "del\x7f", "a‛‛？b", "‛‛", "a ．",
		"．", "．．", "‛‛．", "Ärger ß 𝐀.docx",
	} {
		e.write(e.remote, n, "x")
	}
	out, errOut, exit, err := e.runner.rcloneRun(context.Background(), "lsjson", e.remote)
	if err != nil || exit != 0 {
		t.Fatalf("lsjson: %d %v %s", exit, err, errOut)
	}
	var list []struct{ Name string }
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		t.Fatal(err)
	}
	disk := t.TempDir()
	if _, errOut, exit, err = e.runner.rcloneRun(context.Background(), "copy", e.remote, `:local,encoding="`+windowsEncoding+`":`+disk); err != nil || exit != 0 {
		t.Fatalf("copy: %d %v %s", exit, err, errOut)
	}
	ents, err := os.ReadDir(disk)
	if err != nil {
		t.Fatal(err)
	}
	on := map[string]bool{}
	for _, f := range ents {
		on[f.Name()] = true
	}
	if len(ents) != len(list) {
		t.Fatalf("%d files written for %d listed", len(ents), len(list))
	}
	for _, l := range list {
		if d := engine.DiskName(l.Name); !on[d] {
			t.Errorf("DiskName(%q) = %q, which rclone did not write", l.Name, d)
		}
	}
}

// On a disk that keeps capitals apart, with the rules of Windows switched on:
// a folder whose capitals changed on both sides goes on without a copy or a
// delete, and a run stopped for two names changes nothing.
func TestRealCapitalsChangedOnBothSidesHeal(t *testing.T) {
	caseBlind(t)
	for _, c := range []struct {
		name   string
		files  []string
		rename [2]string
	}{
		{"a folder of many files", []string{"Docs/1", "Docs/2", "Docs/3", "Docs/4", "Docs/5", "Docs/6", "Docs/sub/7", "Docs/e/"}, [2]string{"Docs", "DOCS"}},
		{"the only file", []string{"a.txt"}, [2]string{"a.txt", "A.txt"}},
		{"a folder with the only file", []string{"Sub/a.txt"}, [2]string{"Sub", "SUB"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newReal(t)
			put(t, e.local, c.files...)
			e.link()
			e.want(e.sync(false), engine.OK)
			rename := func(root string) {
				if err := os.Rename(filepath.Join(root, c.rename[0]), filepath.Join(root, c.rename[1])); err != nil {
					t.Fatal(err)
				}
			}
			rename(e.local)
			before := snapshot(t, e.local, e.remote, e.trash)
			res := e.sync(false)
			e.want(res, engine.DuplicateNames)
			if !res.Recheck || !strings.Contains(res.Message, `"`+c.rename[1]+`" on this computer`) {
				t.Errorf("%v %q", res.Recheck, res.Message)
			}
			if after := snapshot(t, e.local, e.remote, e.trash); !slices.Equal(after, before) {
				t.Errorf("the stop changed files:\n%v\nwas\n%v", after, before)
			}
			rename(e.remote)
			healed := snapshot(t, e.local, e.remote, e.trash)
			res = e.sync(false)
			e.want(res, engine.OK)
			if res.Copied != 0 || res.Deleted != 0 {
				t.Errorf("copied %d deleted %d", res.Copied, res.Deleted)
			}
			e.want(e.sync(false), engine.OK)
			if after := snapshot(t, e.local, e.remote, e.trash); !slices.Equal(after, healed) {
				t.Errorf("files changed:\n%v\nwas\n%v", after, healed)
			}
		})
	}
}

// rclone takes the two stored forms of an accent for one name, Windows keeps
// them apart. In a folder that the cloud does not have, only the listing of this
// computer shows them: bisync must not be told to take capitals for nothing
// there, so the stop stays the one that names the file.
func TestRealTwinsOnlyHereAreNotTakenForNewOnes(t *testing.T) {
	caseBlind(t)
	e := newReal(t)
	put(t, e.local, "a.txt")
	e.link()
	put(t, e.local, "New/\u00e9.txt", "New/e\u0301.txt")
	res := e.sync(false)
	e.want(res, engine.DuplicateNames)
	if res.Recheck || !strings.Contains(res.Message, "on this computer") {
		t.Errorf("%v %q", res.Recheck, res.Message)
	}
}

// A run without ignoreCapitals leaves out what appears under another spelling of
// a listed path, and nothing else: no listed path, no new path under the spelling
// of a listed folder, and nothing that the rules before leave out comes back.
// (The names here need a disk that tells capitals apart; on Windows the rules are
// tried in nonplain_windows_test.go.)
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
