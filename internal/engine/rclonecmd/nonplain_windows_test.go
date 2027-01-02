package rclonecmd

// Some folders hold two names that rclone takes for one and Windows keeps
// apart. rclone may not ignore capitals there, so a second spelling that appears
// after the check of a run or link must stay out by other means: nothing of this
// computer is written over, and the next run stops on it.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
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
	"github.com/ArkanArsalan/CloudFerry/internal/testutil"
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

// A file of this computer that changes its capitals while a link works, after
// the cloud was listed and before this computer is, keeps both versions: a link
// writes no list before it copies, so it has no stop like that of a run. In a
// folder with names that look alike rclone does not pair the spellings itself.
// OneDrive refuses such a folder at the preview.
func TestWindowsCapitalsRenamedHereDuringALink(t *testing.T) {
	for _, c := range []struct {
		cloud string
		alike bool
	}{{"drive", false}, {"drive", true}, {"icloud", false}, {"icloud", true}, {"onedrive", false}} {
		for _, listing := range []bool{true, false} {
			for _, newer := range []bool{true, false} {
				moment := "after the copies"
				if listing {
					moment = "as this computer is listed"
				}
				t.Run(fmt.Sprintf("%s/alike %v/%s/cloud newer %v", c.cloud, c.alike, moment, newer), func(t *testing.T) {
					var e *winNames
					if c.cloud == "drive" {
						e = newWinNames(t)
						gapClouds["drive"](e)
					} else {
						e = foldingCloud(t, foldingClouds[c.cloud])
					}
					e.both("report.txt")
					bothOthers(e, 8)
					if c.alike {
						e.both(alikePairs["dotted I and i"]...)
					}
					changed(t, e.local, "report.txt", "mine")
					changed(t, e.cloud, "report.txt", "theirs") // both an hour from now
					at := time.Now().Add(-2 * time.Hour)
					if newer {
						at = time.Now().Add(2 * time.Hour)
					}
					if err := os.Chtimes(filepath.Join(e.cloud, "report.txt"), at, at); err != nil {
						t.Fatal(err)
					}
					p := e.preview()
					renamed := func() bool { return exact(t, e.local, "Report.txt") }
					if listing {
						renamed = renameAtListing(e, "report.txt", "Report.txt")
					} else {
						gapped := false
						e.r.afterCheck = func() { move(t, e.local, "report.txt", "Report.txt"); gapped = true }
						renamed = func() bool { return gapped }
					}
					res, err := e.r.ApplyLink(context.Background(), e.linkReq(), p)
					e.r.afterCheck, e.r.RclonePath = nil, e.exe
					t.Logf("the link: %v %q %v", res.Outcome, res.Message, err)
					if !renamed() {
						t.Fatal("the link ended before the file was renamed")
					}
					if err != nil && !errors.Is(err, engine.ErrPreviewStale) {
						t.Fatal(err)
					}
					e.bothVersionsKept("the link")
					if err != nil || res.Outcome != engine.OK {
						res = e.linkAfterTheStop()
						t.Logf("linked again: %v %q", res.Outcome, res.Message)
						e.bothVersionsKept("linked again")
					}
					// A link that reports names which look alike leaves the
					// pair unlinked: no run follows it.
					if res.Outcome != engine.OK {
						e.ran(res, "linked again")
						return
					}
					e.ran(e.sync(), "the next run")
					e.bothVersionsKept("the next run")
				})
			}
		}
	}
}

// linkAfterTheStop links again. Where the preview names the two spellings, the
// user first gives both sides the same one.
func (e *winNames) linkAfterTheStop() engine.Result {
	e.t.Helper()
	p, err := e.r.PreviewLink(context.Background(), e.linkReq())
	if err != nil {
		if !strings.Contains(err.Error(), `"Report.txt"`) || !strings.Contains(err.Error(), `"report.txt"`) {
			e.t.Fatalf("the next link: %v", err)
		}
		spell(e.t, e.local, "Report.txt", "report.txt")
		spell(e.t, e.cloud, "Report.txt", "report.txt")
		p = e.preview()
	}
	return e.apply(p)
}

// renameAtListing gives the file from of this computer the name to when rclone
// is first asked for the listing of this computer. done reports whether it has.
func renameAtListing(e *winNames, from, to string) (done func() bool) {
	e.t.Helper()
	dir, err := os.MkdirTemp("", "cf")
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = os.RemoveAll(dir) })
	b, err := json.Marshal(renaming{Rclone: e.exe, Listed: e.local,
		From: filepath.Join(e.local, from), To: filepath.Join(e.local, to)})
	if err != nil {
		e.t.Fatal(err)
	}
	file := filepath.Join(dir, "renaming.json")
	if err := os.WriteFile(file, b, 0o600); err != nil {
		e.t.Fatal(err)
	}
	e.r.RclonePath = testutil.SelfAs(e.t, dir, "renaming")
	return func() bool {
		_, err := os.Stat(file + ".done")
		return err == nil
	}
}

// foldingClouds are the destinations of a cloud whose folder takes any capitals:
// rclone knows that of OneDrive and not of iCloud Drive.
var foldingClouds = map[string]func(dir string) string{
	"onedrive": func(dir string) string { return dir },
	"icloud":   func(dir string) string { return ":local,case_sensitive=true:" + dir },
}

// Large, so that writing one takes far longer than stopping rclone, and of one
// length, so that bisync compares two of them before it writes.
var bigMine, bigTheirs = strings.Repeat("mine\n", 1<<20), strings.Repeat("them\n", 1<<20)

// apartCase is a change after the check of a run that leaves the sides with two
// spellings of one name.
type apartCase struct {
	name         string
	files        []string        // in the folder at the last sync
	set          func(*winNames) // further files of the last sync
	before       func(*winNames) // a change that waits for the run
	gap          func(*winNames) // happens after the check
	local, cloud string          // the spellings that the next run names
	fix          func(*winNames) // the user spells them alike again
	keep         []string        // contents that stay somewhere
	dirs         []string        // folders that stay on both sides
	safeLate     bool            // keep holds even if the stop comes too late
}

var apartCases = func() []apartCase {
	inCloud := func(content string) func(*winNames) {
		return func(e *winNames) {
			if content != "" {
				changed(e.t, e.cloud, "report.txt", content)
			}
			move(e.t, e.cloud, "report.txt", "Report.txt")
		}
	}
	here := func(e *winNames) { move(e.t, e.local, "report.txt", "Report.txt") }
	edit := func(rel string) func(*winNames) {
		return func(e *winNames) { changed(e.t, e.local, rel, bigMine) }
	}
	cloudBack := func(from, to string) func(*winNames) {
		return func(e *winNames) { spell(e.t, e.cloud, from, to) }
	}
	localBack := func(e *winNames) { spell(e.t, e.local, "Report.txt", "report.txt") }
	folder := func(e *winNames) { move(e.t, e.cloud, "docs", "DOCS") }
	report, docs := []string{"report.txt"}, []string{"docs/a.txt", "docs/b.txt"}
	return []apartCase{
		{name: "renamed and changed in the cloud, changed here", files: report, before: edit("report.txt"),
			gap: inCloud(bigTheirs), local: "report.txt", cloud: "Report.txt",
			fix: cloudBack("Report.txt", "report.txt"), keep: []string{bigMine, bigTheirs}},
		{name: "renamed and changed in the cloud", files: report, gap: inCloud(bigTheirs),
			local: "report.txt", cloud: "Report.txt", fix: cloudBack("Report.txt", "report.txt"),
			keep: []string{"report.txt", bigTheirs}, safeLate: true},
		{name: "renamed in the cloud", files: report, gap: inCloud(""), local: "report.txt", cloud: "Report.txt",
			fix: cloudBack("Report.txt", "report.txt"), keep: report, safeLate: true},
		{name: "new here, then new in the cloud", before: edit("plan.txt"),
			gap:   func(e *winNames) { changed(e.t, e.cloud, "Plan.txt", bigTheirs) },
			local: "plan.txt", cloud: "Plan.txt", fix: cloudBack("Plan.txt", "plan.txt"),
			keep: []string{bigMine, bigTheirs}},
		{name: "new on both sides", gap: func(e *winNames) {
			changed(e.t, e.local, "notes.txt", bigMine)
			changed(e.t, e.cloud, "Notes.txt", bigTheirs)
		}, local: "notes.txt", cloud: "Notes.txt", fix: cloudBack("Notes.txt", "notes.txt"),
			keep: []string{bigMine, bigTheirs}},
		{name: "folder renamed in the cloud, a file changed here", files: docs,
			set:    func(e *winNames) { changed(e.t, e.local, "docs/a.txt", bigTheirs) },
			before: edit("docs/a.txt"), gap: folder, local: "docs", cloud: "DOCS",
			fix: cloudBack("DOCS", "docs"), keep: []string{bigMine, "docs/b.txt"}},
		{name: "folder renamed in the cloud", files: docs, gap: folder, local: "docs", cloud: "DOCS",
			fix: cloudBack("DOCS", "docs"), keep: docs, safeLate: true},
		{name: "empty folder renamed in the cloud", files: []string{"docs/sub/"}, gap: folder,
			local: "docs", cloud: "DOCS", fix: cloudBack("DOCS", "docs"), dirs: []string{"docs/sub"}},
		{name: "renamed here", files: report, gap: here, local: "Report.txt", cloud: "report.txt",
			fix: localBack, keep: report, safeLate: true},
		{name: "renamed here, changed in the cloud", files: report,
			before: func(e *winNames) { changed(e.t, e.cloud, "report.txt", bigTheirs) },
			gap:    here, local: "Report.txt", cloud: "report.txt", fix: localBack,
			keep: []string{"report.txt", bigTheirs}},
	}
}()

// exact reports whether root has the item rel under just this spelling.
func exact(t *testing.T, root, rel string) bool {
	t.Helper()
	return slices.ContainsFunc(listTree(t, root), func(p string) bool {
		return p == rel+"/" || strings.HasPrefix(p, rel+"=")
	})
}

// spell gives the item from of root the spelling to, as a user does to end a
// stop. Where both are there, the second gets a name of its own.
func spell(t *testing.T, root, from, to string) {
	t.Helper()
	switch {
	case !exact(t, root, from):
	case exact(t, root, to):
		move(t, root, from, "second-"+to)
	default:
		move(t, root, from, to)
	}
}

// brief is a snapshot with long contents cut to their length and a checksum, and
// without what a killed rclone leaves half written.
func brief(list []string) []string {
	list = slices.DeleteFunc(list, func(p string) bool {
		name, _, _ := strings.Cut(p, "=")
		return strings.HasSuffix(name, ".partial")
	})
	for i, p := range list {
		if name, content, ok := strings.Cut(p, "="); ok && len(content) > 100 {
			sum := sha256.Sum256([]byte(content))
			list[i] = fmt.Sprintf("%s=%d bytes %x", name, len(content), sum[:4])
		}
	}
	return list
}

// runApart runs c on the linked folder of e. Every content stays and the folder
// syncs again once the names are spelled alike. With stops, the run must also
// stop before it writes anything, and the next one name both spellings.
func (e *winNames) runApart(c apartCase, stops bool) {
	t := e.t
	t.Helper()
	if c.before != nil {
		c.before(e)
	}
	var seen []string
	e.r.afterCheck = func() { c.gap(e); seen = brief(e.snapshot()) }
	res := e.sync()
	e.r.afterCheck = nil
	if seen == nil {
		t.Fatalf("the run stopped before the gap: %q", res.Message)
	}
	kept := func(step string) {
		t.Helper()
		for _, v := range c.keep {
			if !holdsContent(t, v, e.local, e.cloud, e.trash) {
				t.Errorf("%s: a version of %d bytes, %.20q, is gone: %v", step, len(v), v, brief(e.snapshot()))
			}
		}
	}
	untouched := func(step string) {
		t.Helper()
		if now := brief(e.snapshot()); stops && !slices.Equal(now, seen) {
			t.Errorf("%s changed files:\n%v\nwas\n%v", step, now, seen)
		}
	}
	t.Logf("the run: %v %q", res.Outcome, res.Message)
	if stops && (res.Outcome != engine.DuplicateNames || !res.Recheck) {
		t.Errorf("the run was not stopped: %v %q", res.Outcome, res.Message)
	}
	untouched("the run")
	kept("the run")
	res = e.sync()
	t.Logf("the next run: %v %q", res.Outcome, res.Message)
	// The check names two spellings: one on each side, or two in the cloud.
	apart := res.Outcome == engine.DuplicateNames &&
		(strings.Contains(res.Message, "on this computer and") || strings.Contains(res.Message, "in the cloud: "))
	if want := fmt.Sprintf("%q on this computer and %q in the cloud", c.local, c.cloud); stops && (res.Outcome != engine.DuplicateNames || !strings.Contains(res.Message, want)) {
		t.Errorf("the next run: %v %q, want %s", res.Outcome, res.Message, want)
	}
	untouched("the next run")
	kept("the next run")
	if apart {
		c.fix(e)
	}
	res = e.sync()
	t.Logf("spelled alike: %v %q", res.Outcome, res.Message)
	if res.Outcome == engine.NeedsRelink && !stops { // the app offers it
		e.unlink()
		res = e.apply(e.preview())
		t.Logf("linked again: %v %q", res.Outcome, res.Message)
	}
	e.ran(res, "spelled alike")
	kept("spelled alike")
	e.ran(e.sync(), "at last")
	kept("at last")
	// A run that is not stopped may remove an empty folder for the moment.
	for _, d := range c.dirs {
		for _, root := range []string{e.local, e.cloud} {
			if !slices.ContainsFunc(listTree(t, root), func(p string) bool { return strings.EqualFold(p, d+"/") }) {
				t.Errorf("at last: the folder %s is gone: %v", d, brief(e.snapshot()))
			}
		}
	}
}

// apartPair is a linked folder for c with n other files on the cloud of that
// name, and with alike also names that rclone takes for one.
func apartPair(t *testing.T, cloud string, c apartCase, n int, alike bool) *winNames {
	t.Helper()
	var e *winNames
	if cloud == "drive" {
		e = newWinNames(t)
		gapClouds["drive"](e)
	} else {
		e = foldingCloud(t, foldingClouds[cloud])
	}
	put(t, e.local, c.files...)
	if c.set != nil {
		c.set(e)
	}
	others(e, n)
	e.linkNow()
	if alike {
		e.both(alikePairs["dotted I and i"]...)
		e.ran(e.sync(), "with the pair")
	}
	return e
}

// On iCloud Drive and OneDrive no second spelling can appear beside a file, and
// a lookup in the cloud takes any capitals. A name that changes its capitals
// there while a re-link or a run works must be taken for that item: a rule that
// leaves the new spelling out lets this computer's version be written over it.
// rclone does not know that iCloud Drive takes any capitals.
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
	}
	// A run in a folder where rclone may not ignore capitals is stopped.
	for _, cloud := range []string{"icloud", "onedrive"} {
		for _, c := range apartCases {
			for _, n := range []int{8, 100} {
				t.Run(fmt.Sprintf("a run/%s/%s/%d files", cloud, c.name, n), func(t *testing.T) {
					apartPair(t, cloud, c, n, true).runApart(c, true)
				})
			}
		}
	}
}

// A remote of the user's own, such as Dropbox, is known to take any capitals
// only by what rclone says of it.
func TestWindowsCapitalsChangedInACloudThatRcloneKnows(t *testing.T) {
	for _, c := range apartCases[:2] {
		t.Run(c.name, func(t *testing.T) {
			e := apartPair(t, "onedrive", c, 8, true)
			e.r.FoldsCapitals = nil
			e.runApart(c, true)
		})
	}
}

// late makes the stops of e come too late: they kill a program that stands for
// rclone, and the rclone behind it runs to its end.
func late(e *winNames) {
	e.t.Helper()
	dir, err := os.MkdirTemp("", "cf")
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.WriteFile(filepath.Join(dir, "late.txt"), []byte(e.exe), 0o600); err != nil {
		e.t.Fatal(err)
	}
	e.r.RclonePath = testutil.SelfAs(e.t, dir, "late")
}

// The stop is a race with rclone's first write. Some cases lose nothing even
// when it comes too late; what the others lose then is logged.
func TestWindowsCapitalsWhenTheStopComesTooLate(t *testing.T) {
	for _, cloud := range []string{"icloud", "onedrive"} {
		for _, c := range apartCases {
			t.Run(cloud+"/"+c.name, func(t *testing.T) {
				e := apartPair(t, cloud, c, 8, true)
				if c.before != nil {
					c.before(e)
				}
				report := func(step string, res engine.Result) {
					t.Helper()
					t.Logf("%s: %v %q\n %v", step, res.Outcome, res.Message, brief(e.snapshot()))
					for _, v := range c.keep {
						if holdsContent(t, v, e.local, e.cloud, e.trash) {
							continue
						}
						if c.safeLate {
							t.Errorf("%s: a version of %d bytes, %.20q, is gone", step, len(v), v)
						} else {
							t.Logf("%s: LOST %d bytes, %.20q", step, len(v), v)
						}
					}
				}
				gapped := false
				late(e)
				e.r.afterCheck = func() { c.gap(e); gapped = true }
				res := e.sync()
				e.r.afterCheck, e.r.RclonePath = nil, e.exe
				if !gapped {
					t.Fatalf("the run stopped before the gap: %q", res.Message)
				}
				report("the run", res)
				res = e.sync()
				report("the next run", res)
				if res.Outcome == engine.DuplicateNames && strings.Contains(res.Message, "on this computer and") {
					c.fix(e)
				}
				res = e.sync()
				if res.Outcome == engine.NeedsRelink { // the app offers it
					report("spelled alike", res)
					e.unlink()
					res = e.apply(e.preview())
				}
				report("spelled alike", res)
				report("at last", e.sync())
			})
		}
	}
}

// Where rclone may ignore capitals, it pairs the two spellings itself. Google
// Drive holds both, so there the other spellings are left out of a run with
// names that look alike. Either way no content is lost, whether the run is
// stopped or not, but for one case, which is logged.
func TestWindowsCapitalsApartInTheGapOfOtherRuns(t *testing.T) {
	for _, run := range []struct {
		cloud string
		alike bool
	}{{"drive", false}, {"onedrive", false}, {"icloud", false}, {"drive", true}} {
		for _, c := range apartCases {
			t.Run(fmt.Sprintf("%s/alike %v/%s", run.cloud, run.alike, c.name), func(t *testing.T) {
				e := apartPair(t, run.cloud, c, 8, run.alike)
				// The rules hide the new spelling of a file renamed here, and so
				// rclone does not see the file that it writes the cloud's version
				// over: the version before both changes gets no copy in the trash.
				if run.alike && c.name == "renamed here, changed in the cloud" {
					defer func() {
						t.Logf("the version before both changes is kept: %v", holdsContent(t, "report.txt", e.local, e.cloud, e.trash))
					}()
					c.keep = []string{bigTheirs}
				}
				e.runApart(c, false)
			})
		}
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
