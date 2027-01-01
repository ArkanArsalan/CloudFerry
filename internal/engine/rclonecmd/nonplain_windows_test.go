package rclonecmd

// Some folders hold two names that rclone takes for one and Windows keeps
// apart. rclone may not ignore capitals there, so a second spelling that appears
// after the check of a run or link must stay out by other means: nothing of this
// computer is written over, and the next run stops on it.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// The pairs that look alike to rclone and not to Windows.
var alikePairs = map[string][]string{
	"accents stored two ways": {"\u00e9.txt", "e\u0301.txt"},
	"dotted I and i":          {"\u0130.txt", "i.txt"},
}

// both gives each side a file of this computer, with the same content and time:
// a copy by rclone would take two of the names for one.
func (e *winNames) both(paths ...string) {
	e.t.Helper()
	put(e.t, e.local, paths...)
	for _, p := range paths {
		from, to := filepath.Join(e.local, filepath.FromSlash(p)), filepath.Join(e.cloud, filepath.FromSlash(p))
		b, err := os.ReadFile(from)
		if err != nil {
			e.t.Fatal(err)
		}
		fi, err := os.Stat(from)
		if err != nil {
			e.t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
			e.t.Fatal(err)
		}
		if err := os.WriteFile(to, b, 0o600); err != nil {
			e.t.Fatal(err)
		}
		if err := os.Chtimes(to, fi.ModTime(), fi.ModTime()); err != nil {
			e.t.Fatal(err)
		}
	}
}

func bothOthers(e *winNames, n int) {
	e.t.Helper()
	for i := range n {
		e.both(fmt.Sprintf("other%03d", i))
	}
}

// read is the content of rel under root, "" if it is not there.
func read(root, rel string) string {
	b, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	return string(b)
}

// twins gives the cloud a second spelling of a file and of a folder that both
// sides have, and a new file in that folder under its own spelling.
func twins(e *winNames) {
	e.t.Helper()
	if err := os.MkdirAll(filepath.Join(e.cloud, "DOCS"), 0o700); err != nil {
		e.t.Fatal(err)
	}
	changed(e.t, e.cloud, "Report.txt", "REP")
	changed(e.t, e.cloud, "DOCS/new.txt", "twin")
	changed(e.t, e.cloud, "DOCS/x.txt", "TWIN")
	changed(e.t, e.cloud, "docs/new.txt", "fine")
}

// twinsStayOut wants nothing of the second spellings on this computer.
func (e *winNames) twinsStayOut(step string) {
	e.t.Helper()
	for _, root := range []string{e.local, e.trash} {
		for _, p := range listTree(e.t, root) {
			if _, c, ok := strings.Cut(p, "="); ok && slices.Contains([]string{"REP", "twin", "TWIN"}, c) {
				e.t.Errorf("%s: a second spelling reached this computer: %s", step, p)
			}
		}
	}
}

// newArrived wants the new file that came into the folder under its own
// spelling.
func (e *winNames) newArrived(step string) {
	e.t.Helper()
	if got := read(e.local, "docs/new.txt"); got != "fine" {
		e.t.Errorf("%s: docs/new.txt is %q", step, got)
	}
}

// ran wants a run or link that did its work: rclone reports the pair that looks
// alike as two items with one name.
func (e *winNames) ran(res engine.Result, step string) {
	e.t.Helper()
	if res.Outcome != engine.OK && res.Outcome != engine.DuplicateNames {
		e.t.Fatalf("%s: %v %q\n%s", step, res.Outcome, res.Message, strings.Join(res.Log, "\n"))
	}
}

// stopsOnTwins wants the next runs to name the pairs until the user has removed
// the second spellings.
func (e *winNames) stopsOnTwins() {
	e.t.Helper()
	seen := e.snapshot()
	for _, c := range []struct{ both, second string }{{`"DOCS" and "docs"`, "DOCS"}, {`"Report.txt" and "report.txt"`, "Report.txt"}} {
		res := e.sync()
		e.want(res, engine.DuplicateNames, "the next run")
		if !strings.Contains(res.Message, "in the cloud: "+c.both) {
			e.t.Errorf("the next run: %q, want %s", res.Message, c.both)
		}
		e.unchanged(seen, "the stopped run")
		if err := os.RemoveAll(filepath.Join(e.cloud, c.second)); err != nil {
			e.t.Fatal(err)
		}
		seen = e.snapshot()
	}
}

func TestWindowsSecondSpellingBesideNamesThatLookAlike(t *testing.T) {
	for name, pair := range alikePairs {
		for _, n := range []int{8, 100} {
			t.Run(fmt.Sprintf("%s/%d files", name, n), func(t *testing.T) {
				e := newWinNames(t)
				gapClouds["drive"](e)
				put(t, e.local, "report.txt", "docs/x.txt")
				others(e, n)
				e.linkNow()
				e.both(pair...)
				e.ran(e.sync(), "with the pair")
				changed(t, e.local, "report.txt", "mine")
				gapped := false
				e.r.afterCheck = func() { twins(e); gapped = true }
				res := e.sync()
				e.r.afterCheck = nil
				if !gapped {
					t.Fatalf("the run stopped before the gap: %q", res.Message)
				}
				e.ran(res, "the run")
				e.twinsStayOut("the run")
				e.newArrived("the run")
				if here, there := read(e.local, "report.txt"), read(e.cloud, "report.txt"); here != "mine" || there != "mine" {
					t.Errorf("the edit: %q here, %q in the cloud", here, there)
				}
				e.stopsOnTwins()
				e.ran(e.sync(), "put right")
			})
		}
	}
}

// A first link and a re-link can only reach a folder with the dotted I: the
// preview refuses the two ways of storing accents. rclone takes İ and i for one
// name in the first sync of a link, so the link is reported as failed: the user
// renames and links again.
func TestWindowsSecondSpellingBesideNamesThatLookAlikeInALink(t *testing.T) {
	for _, flow := range []string{"first link", "re-link"} {
		for _, newer := range []string{"here", "in the cloud"} {
			for _, n := range []int{8, 100} {
				t.Run(fmt.Sprintf("%s/newer %s/%d files", flow, newer, n), func(t *testing.T) {
					e := newWinNames(t)
					gapClouds["drive"](e)
					e.both(slices.Concat([]string{"report.txt", "docs/x.txt"}, alikePairs["dotted I and i"])...)
					bothOthers(e, n)
					if flow == "re-link" {
						e.ran(e.apply(e.preview()), "the first link")
						e.unlink()
					}
					if newer == "here" {
						changed(t, e.cloud, "report.txt", "theirs")
						changed(t, e.local, "report.txt", "mine")
					} else {
						changed(t, e.local, "report.txt", "mine")
						changed(t, e.cloud, "report.txt", "theirs")
					}
					p := e.preview()
					gapped := false
					e.r.afterCheck = func() { twins(e); gapped = true }
					res := e.apply(p)
					e.r.afterCheck = nil
					if !gapped {
						t.Fatalf("the link stopped before the gap: %q", res.Message)
					}
					e.ran(res, "the link")
					t.Logf("the link: %v %q", res.Outcome, res.Message)
					e.twinsStayOut("the link")
					// The cloud wins a link, so an older version of the cloud goes
					// to the trash, or the newer one of this computer stays.
					all := slices.Concat(listTree(t, e.local), listTree(t, e.trash))
					if !slices.ContainsFunc(all, func(p string) bool { return strings.HasSuffix(p, "=mine") }) {
						t.Errorf("the edit of this computer is gone: %v", all)
					}
					e.stopsOnTwins()
					// A twin folder hides its namesake from the first sync of
					// a link: what is new there arrives with the next link.
					for _, root := range []string{e.local, e.cloud} {
						if err := os.Remove(filepath.Join(root, "i.txt")); err != nil {
							t.Fatal(err)
						}
					}
					e.want(e.apply(e.preview()), engine.OK, "linked again")
					e.twinsStayOut("linked again")
					e.newArrived("linked again")
				})
			}
		}
	}
	t.Run("two ways of storing accents", func(t *testing.T) {
		e := newWinNames(t)
		gapClouds["drive"](e)
		e.both(alikePairs["accents stored two ways"]...)
		before := e.snapshot()
		if _, err := e.r.PreviewLink(context.Background(), e.linkReq()); err == nil || !strings.Contains(err.Error(), "two items") {
			t.Errorf("PreviewLink: %v", err)
		}
		if after := e.snapshot(); !slices.Equal(slices.DeleteFunc(after, isMarker), slices.DeleteFunc(before, isMarker)) {
			t.Errorf("the refused link changed files: %v, was %v", after, before)
		}
	})
}

func isMarker(p string) bool { return strings.Contains(p, MarkerName) }

// A change of capitals on this computer after the check loses nothing: the file
// stays here with its content, and the cloud has it again at the latest after
// the next run. In a link, every version stays here or in the trash.
func TestWindowsCapitalsChangedInTheGapBesideNamesThatLookAlike(t *testing.T) {
	for _, n := range []int{8, 100} {
		t.Run(fmt.Sprintf("a run/%d files", n), func(t *testing.T) {
			e := newWinNames(t)
			gapClouds["drive"](e)
			put(t, e.local, "report.txt")
			others(e, n)
			e.linkNow()
			e.both(alikePairs["dotted I and i"]...)
			e.ran(e.sync(), "with the pair")
			e.r.afterCheck = func() { move(t, e.local, "report.txt", "Report.txt") }
			e.ran(e.sync(), "the run")
			e.r.afterCheck = nil
			if got := read(e.local, "Report.txt"); got != "report.txt" {
				t.Errorf("here: %q", got)
			}
			e.ran(e.sync(), "the next run")
			if here, there := read(e.local, "Report.txt"), read(e.cloud, "Report.txt"); here != "report.txt" || there != "report.txt" {
				t.Errorf("%q here, %q in the cloud", here, there)
			}
		})
		t.Run(fmt.Sprintf("a link/%d files", n), func(t *testing.T) {
			e := newWinNames(t)
			gapClouds["drive"](e)
			e.both(slices.Concat([]string{"report.txt"}, alikePairs["dotted I and i"])...)
			bothOthers(e, n)
			changed(t, e.local, "report.txt", "mine")
			changed(t, e.cloud, "report.txt", "theirs")
			p := e.preview()
			// The user writes a file and changes its capitals while the link
			// compares and copies.
			e.r.afterCheck = func() {
				changed(t, e.local, "other000", "written since")
				move(t, e.local, "other000", "Other000")
			}
			e.ran(e.apply(p), "the link")
			e.r.afterCheck = nil
			all := slices.Concat(listTree(t, e.local), listTree(t, e.trash))
			for _, want := range []string{"=mine", "=written since"} {
				if !slices.ContainsFunc(all, func(p string) bool { return strings.HasSuffix(p, want) }) {
					t.Errorf("a version of this computer is gone, %q: %v", want, all)
				}
			}
		})
	}
}

// On iCloud Drive and OneDrive no second spelling can appear beside a file, and
// a lookup in the cloud takes any capitals. A file that the cloud renames by
// capitals while a run or a re-link works must then be taken for that file: a
// rule that leaves the new spelling out lets this computer's version be written
// over it. rclone does not know that iCloud Drive takes any capitals.
func TestWindowsCapitalsChangedInTheCloudInTheGap(t *testing.T) {
	folds := map[string]func(dir string) string{
		"onedrive": func(dir string) string { return dir },
		"icloud":   func(dir string) string { return ":local,case_sensitive=true:" + dir },
	}
	for name, dest := range folds {
		for _, n := range []int{8, 100} {
			t.Run(fmt.Sprintf("re-link/%s/%d files", name, n), func(t *testing.T) {
				e := foldingCloud(t, dest)
				e.both(slices.Concat([]string{"report.txt"}, alikePairs["dotted I and i"])...)
				bothOthers(e, n)
				e.ran(e.apply(e.preview()), "the first link")
				e.unlink()
				changed(t, e.local, "report.txt", "mine")
				changed(t, e.cloud, "report.txt", "theirs")
				p := e.preview()
				gapped := false
				e.r.afterCheck = func() { move(t, e.cloud, "report.txt", "Report.txt"); gapped = true }
				res := e.apply(p)
				e.r.afterCheck = nil
				if !gapped {
					t.Fatalf("the link stopped before the gap: %q", res.Message)
				}
				t.Logf("the link: %v %q", res.Outcome, res.Message)
				e.bothVersionsKept("the link")
			})
		}
	}
	// A change on both sides of a file that OneDrive renames meanwhile is not
	// covered: bisync writes this computer's version over it on every system.
	for _, n := range []int{8, 100} {
		t.Run(fmt.Sprintf("a run/icloud/%d files", n), func(t *testing.T) {
			e := foldingCloud(t, folds["icloud"])
			put(t, e.local, "report.txt")
			others(e, n)
			e.linkNow()
			e.both(alikePairs["dotted I and i"]...)
			e.ran(e.sync(), "with the pair")
			changed(t, e.local, "report.txt", "mine")
			gapped := false
			e.r.afterCheck = func() {
				changed(t, e.cloud, "report.txt", "theirs")
				move(t, e.cloud, "report.txt", "Report.txt")
				gapped = true
			}
			res := e.sync()
			e.r.afterCheck = nil
			if !gapped {
				t.Fatalf("the run stopped before the gap: %q", res.Message)
			}
			t.Logf("the run: %v %q", res.Outcome, res.Message)
			e.bothVersionsKept("the run")
			res = e.sync()
			t.Logf("the next run: %v %q", res.Outcome, res.Message)
			e.bothVersionsKept("the next run")
		})
	}
}

// foldingCloud is a pair whose cloud takes two spellings for one.
func foldingCloud(t *testing.T, dest func(dir string) string) *winNames {
	t.Helper()
	e := newWinNames(t)
	dir, err := os.MkdirTemp("", "cf")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	e.cloud, e.dest = dir, dest(dir)
	e.r.FoldsCapitals = func(string) bool { return true }
	return e
}

// bothVersionsKept wants the version of this computer and that of the cloud
// still somewhere.
func (e *winNames) bothVersionsKept(step string) {
	e.t.Helper()
	all := slices.Concat(listTree(e.t, e.local), listTree(e.t, e.cloud), listTree(e.t, e.trash))
	for _, want := range []string{"=mine", "=theirs"} {
		if !slices.ContainsFunc(all, func(p string) bool { return strings.HasSuffix(p, want) }) {
			e.t.Errorf("%s: a version is gone, %q: %v", step, want, all)
		}
	}
}
