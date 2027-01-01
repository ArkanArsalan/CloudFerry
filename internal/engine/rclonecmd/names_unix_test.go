//go:build unix

package rclonecmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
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
