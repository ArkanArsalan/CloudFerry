package rclonecmd

// Some folders hold two names that rclone takes for one and Windows keeps
// apart. rclone may not ignore capitals there, so a second spelling that appears
// after the check of a run or link must stay out by other means: nothing of this
// computer is written over, and the next run stops on it.

import (
	"context"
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

// foldingClouds are the destinations of a cloud whose folder takes any capitals:
// rclone knows that of OneDrive and not of iCloud Drive.
var foldingClouds = map[string]func(dir string) string{
	"onedrive": func(dir string) string { return dir },
	"icloud":   func(dir string) string { return ":local,case_sensitive=true:" + dir },
}

// On iCloud Drive and OneDrive no second spelling can appear beside a file, and
// a lookup in the cloud takes any capitals. A file that the cloud renames by
// capitals while a re-link works must then be taken for that file: a rule that
// leaves the new spelling out lets this computer's version be written over it.
// A run keeps the rule: without it the renamed file is written over this
// computer's with no copy in the trash. rclone does not know that iCloud Drive
// takes any capitals.
func TestWindowsCapitalsChangedInTheCloudInTheGap(t *testing.T) {
	// A re-link reaches a folder with such a pair only where rclone does not
	// know that the cloud takes any capitals: elsewhere the preview refuses it.
	for _, n := range []int{8, 100} {
		t.Run(fmt.Sprintf("re-link/icloud/%d files", n), func(t *testing.T) {
			e := foldingCloud(t, foldingClouds["icloud"])
			e.both(slices.Concat([]string{"report.txt"}, alikePairs["dotted I and i"])...)
			bothOthers(e, n)
			e.ran(e.apply(e.preview()), "the first link")
			e.unlink()
			changed(t, e.local, "report.txt", "mine")
			changed(t, e.cloud, "report.txt", "theirs")
			newer := time.Now().Add(2 * time.Hour) // the cloud has the newer file
			if err := os.Chtimes(filepath.Join(e.cloud, "report.txt"), newer, newer); err != nil {
				t.Fatal(err)
			}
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
		// bisync sends this computer's version over the renamed file: only
		// this computer's version is checked (a known limit of such folders).
		t.Run(fmt.Sprintf("a run/icloud/%d files", n), func(t *testing.T) {
			e := foldingCloud(t, foldingClouds["icloud"])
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
			if !holdsContent(t, "mine", e.local, e.trash) {
				t.Errorf("the run: the version of this computer is gone: %v", listTree(t, e.local))
			}
			res = e.sync()
			t.Logf("the next run: %v %q", res.Outcome, res.Message)
			if !holdsContent(t, "mine", e.local, e.trash) {
				t.Errorf("the next run: the version of this computer is gone: %v", listTree(t, e.local))
			}
		})
	}
}

// A file changed here that the cloud changes and renames by capitals while the
// run works is taken by bisync for one deleted there and one new: it would send
// this computer's version, which a cloud that takes any capitals writes over the
// new one. The run is stopped before that and the next run names both.
func TestWindowsRenamedAndChangedInTheCloudInTheGap(t *testing.T) {
	// Large, so that sending it takes far longer than stopping rclone.
	mine := strings.Repeat("mine\n", 4<<20)
	for _, cloud := range []string{"drive", "onedrive", "icloud"} {
		for _, n := range []int{8, 100} {
			t.Run(fmt.Sprintf("%s/%d files", cloud, n), func(t *testing.T) {
				var e *winNames
				if cloud == "drive" {
					e = newWinNames(t)
					gapClouds["drive"](e)
				} else {
					e = foldingCloud(t, foldingClouds[cloud])
				}
				put(t, e.local, "report.txt")
				others(e, n)
				e.linkNow()
				changed(t, e.local, "report.txt", mine)
				gapped := false
				e.r.afterCheck = func() {
					changed(t, e.cloud, "report.txt", "theirs")
					move(t, e.cloud, "report.txt", "Report.txt")
					newer := time.Now().Add(2 * time.Hour)
					if err := os.Chtimes(filepath.Join(e.cloud, "Report.txt"), newer, newer); err != nil {
						t.Fatal(err)
					}
					gapped = true
				}
				res := e.sync()
				e.r.afterCheck = nil
				if !gapped {
					t.Fatalf("the run stopped before the gap: %q", res.Message)
				}
				untouched := func(step string) {
					t.Helper()
					if read(e.local, "report.txt") != mine {
						t.Errorf("%s: the file of this computer is not as it was", step)
					}
					if got := read(e.cloud, "Report.txt"); got != "theirs" {
						t.Errorf("%s: the file of the cloud holds %d bytes, want the new version", step, len(got))
					}
				}
				if res.Outcome != engine.DuplicateNames || !res.Recheck {
					t.Errorf("the run: %v %q", res.Outcome, res.Message)
				}
				untouched("the run")
				res = e.sync()
				e.want(res, engine.DuplicateNames, "the next run")
				if !strings.Contains(res.Message, `"report.txt" on this computer and "Report.txt" in the cloud`) {
					t.Errorf("the next run: %q", res.Message)
				}
				untouched("the next run")
				// The user gives both the same spelling: the run goes on, and
				// both versions are kept.
				move(t, e.cloud, "Report.txt", "report.txt")
				e.want(e.sync(), engine.OK, "spelled alike")
				for _, v := range []string{mine, "theirs"} {
					if !holdsContent(t, v, e.local, e.cloud, e.trash) {
						t.Errorf("spelled alike: a version of %d bytes is gone", len(v))
					}
				}
			})
		}
	}
}

// nonPlainPair is a linked pair in whose folder rclone may not ignore capitals.
func nonPlainPair(t *testing.T, cloud string, n int) *winNames {
	t.Helper()
	var e *winNames
	if cloud == "drive" {
		e = newWinNames(t)
		gapClouds["drive"](e)
	} else {
		e = foldingCloud(t, foldingClouds[cloud])
	}
	others(e, n)
	e.linkNow()
	e.both(alikePairs["dotted I and i"]...)
	e.ran(e.sync(), "with the pair")
	return e
}

// A new file on each side after the check, under names that differ only in
// capitals, in a folder where rclone may not ignore capitals: bisync would copy
// each to the other side, and Windows would write the one of the cloud over the
// one here. The run is stopped before that.
func TestWindowsNewOnBothSidesInTheGap(t *testing.T) {
	// appear runs a sync during whose gap the two files appear, and returns all
	// files as they were at that moment.
	appear := func(e *winNames, theirs string) []string {
		e.t.Helper()
		var seen []string
		e.r.afterCheck = func() {
			changed(e.t, e.local, "notes.txt", "mine")
			changed(e.t, e.cloud, "Notes.txt", theirs)
			seen = e.snapshot()
		}
		res := e.sync()
		e.r.afterCheck = nil
		if seen == nil {
			e.t.Fatalf("the run stopped before the gap: %q", res.Message)
		}
		if res.Outcome != engine.DuplicateNames || !res.Recheck {
			e.t.Errorf("the run: %v %q", res.Outcome, res.Message)
		}
		return seen
	}
	// Large, so that copying it takes far longer than stopping rclone.
	theirs := strings.Repeat("theirs\n", 3<<20)
	for _, cloud := range []string{"drive", "icloud"} {
		for _, n := range []int{8, 100} {
			t.Run(fmt.Sprintf("%s/%d files", cloud, n), func(t *testing.T) {
				e := nonPlainPair(t, cloud, n)
				listings := func() []string {
					var out []string
					for _, f := range matches(t, e.work, "*.lst") {
						b, err := os.ReadFile(f)
						if err != nil {
							t.Fatal(err)
						}
						out = append(out, f+"\n"+string(b))
					}
					return out
				}
				before := listings()
				seen := appear(e, theirs)
				untouched := func(step string) {
					t.Helper()
					if got := e.snapshot(); !slices.Equal(got, seen) {
						t.Errorf("%s changed files:\n%v\nwas\n%v", step, cut(got), cut(seen))
					}
				}
				untouched("the run")
				if !slices.Equal(listings(), before) {
					t.Error("the stopped run changed the listings")
				}
				res := e.sync()
				e.want(res, engine.DuplicateNames, "the next run")
				if !strings.Contains(res.Message, `"notes.txt" on this computer and "Notes.txt" in the cloud`) {
					t.Errorf("the next run: %q", res.Message)
				}
				untouched("the next run")
				if locks := matches(t, e.work, "*.lck"); len(locks) != 0 {
					t.Errorf("a lock stays: %v", locks)
				}
				// The user gives both the same spelling: the run goes on, and
				// both files are kept.
				move(t, e.cloud, "Notes.txt", "notes.txt")
				e.ran(e.sync(), "spelled alike")
				for _, v := range []string{"mine", theirs} {
					if !holdsContent(t, v, e.local, e.cloud, e.trash) {
						t.Errorf("spelled alike: a version of %d bytes is gone", len(v))
					}
				}
			})
		}
	}
	// rclone can copy a small file before it is stopped. How often that happens
	// here is only logged.
	t.Run("small files", func(t *testing.T) {
		const runs = 10
		first := 0
		for i := range runs {
			t.Run(strconv.Itoa(i), func(t *testing.T) {
				e := nonPlainPair(t, "icloud", 8)
				seen := appear(e, "theirs")
				if got := e.snapshot(); !slices.Equal(got, seen) {
					first++
					t.Logf("rclone wrote first:\n%v\nwas\n%v", got, seen)
				}
			})
		}
		t.Logf("rclone wrote before it was stopped in %d of %d runs", first, runs)
	})
}

// cut is a snapshot with its long contents cut, for a message.
func cut(snapshot []string) []string {
	out := slices.Clone(snapshot)
	for i, line := range out {
		if len(line) > 80 {
			out[i] = fmt.Sprintf("%s... (%d bytes)", line[:80], len(line))
		}
	}
	return out
}

// holdsContent reports whether a file under one of roots has exactly content.
func holdsContent(t *testing.T, content string, roots ...string) bool {
	t.Helper()
	found := false
	for _, root := range roots {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || found {
				return err
			}
			b, err := os.ReadFile(p)
			found = string(b) == content
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return found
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
