package rclonecmd

// Windows takes two names that differ only in capital letters for one, and
// opens an item by its short name (FR-46, D-080 b). Every case is tried as sync,
// first link, re-link and repair, with a few files and with a hundred: a stop
// changes no file on either side or in the trash, and the user's fix lets the
// next run go on without a lost or a doubled file.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/journal"
	winplatform "github.com/ArkanArsalan/CloudFerry/internal/platform/windows"
	"github.com/ArkanArsalan/CloudFerry/internal/syncer"
	"github.com/ArkanArsalan/CloudFerry/internal/testutil"
	"github.com/ArkanArsalan/CloudFerry/internal/watcher"
)

// caseSensitive makes a new folder keep capitals apart, as a cloud can.
func caseSensitive(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("fsutil", "file", "setCaseSensitiveInfo", dir, "enable").CombinedOutput(); err != nil {
		t.Fatalf("cannot make %s case sensitive: %v: %s", dir, err, out)
	}
}

// winNames is a pair of the program: its runner, with the checks of Windows,
// and a cloud that keeps capitals apart.
type winNames struct {
	*winRclone
	r    *Runner
	dest string // the cloud as the program is given it
}

func newWinNames(t *testing.T) *winNames {
	t.Helper()
	w := newWinRclone(t)
	// bisync names its listings after both folders, and a name on Windows holds
	// 255 characters: the folders of long test names get short paths.
	short, err := os.MkdirTemp("", "cf")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	w.local, w.cloud, w.work, w.trash = filepath.Join(short, "l"), filepath.Join(short, "r"), filepath.Join(short, "w"), filepath.Join(short, "t")
	for _, d := range []string{w.local, w.work, w.trash} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	caseSensitive(t, w.cloud)
	return &winNames{w, &Runner{RclonePath: w.exe, RcloneConfig: w.cfg, StopTimeout: 10 * time.Second,
		InnerMounts: winplatform.InnerMounts, Shortcuts: winplatform.Shortcuts}, w.cloud}
}

func (e *winNames) req() engine.Request {
	return engine.Request{Local: e.local, Dest: e.dest, WorkDir: e.work, TrashRoot: e.trash, FiltersFile: e.filters, MaxDeletePercent: 25}
}

func (e *winNames) linkReq() engine.LinkRequest {
	return engine.LinkRequest{Local: e.local, Dest: e.dest, WorkDir: e.work, TrashRoot: e.trash, FiltersFile: e.filters}
}

func (e *winNames) sync() engine.Result {
	e.t.Helper()
	res, err := e.r.Sync(context.Background(), e.req())
	if err != nil {
		e.t.Fatalf("Sync: %v", err)
	}
	return res
}

func (e *winNames) preview() engine.Preview {
	e.t.Helper()
	p, err := e.r.PreviewLink(context.Background(), e.linkReq())
	if err != nil {
		e.t.Fatalf("PreviewLink: %v", err)
	}
	return p
}

func (e *winNames) apply(p engine.Preview) engine.Result {
	e.t.Helper()
	res, err := e.r.ApplyLink(context.Background(), e.linkReq(), p)
	if err != nil {
		e.t.Fatalf("ApplyLink: %v", err)
	}
	return res
}

func (e *winNames) linkNow() {
	e.t.Helper()
	e.want(e.apply(e.preview()), engine.OK, "the link")
}

func (e *winNames) want(res engine.Result, o engine.Outcome, step string) {
	e.t.Helper()
	if res.Outcome != o {
		e.t.Fatalf("%s: %v %q, want %v\n%s", step, res.Outcome, res.Message, o, strings.Join(res.Log, "\n"))
	}
}

// mirror gives the cloud what this computer has, with the same times, the
// shortcut of Windows aside.
func (e *winNames) mirror() {
	e.t.Helper()
	if out, code := e.run("copy", e.local, e.cloud, "--create-empty-src-dirs", "--exclude", "/My Music", "--exclude", "/My Music/**"); code != 0 {
		e.t.Fatalf("copy: %d %s", code, out)
	}
}

// unlink forgets the link, as signing in to another account does.
func (e *winNames) unlink() {
	e.t.Helper()
	for _, f := range matches(e.t, e.work, "*.lst*") {
		if err := os.Remove(f); err != nil {
			e.t.Fatal(err)
		}
	}
}

// failListings sets the listings aside, as bisync does after an error.
func (e *winNames) failListings() {
	e.t.Helper()
	lst := matches(e.t, e.work, "*.lst")
	if len(lst) == 0 {
		e.t.Fatal("no listings")
	}
	for _, f := range lst {
		if err := os.Rename(f, f+"-err"); err != nil {
			e.t.Fatal(err)
		}
	}
}

// snapshot is every file and folder of both sides and of the trash, with the
// content of the files. The shortcut of Windows is not a file of the folder.
func (e *winNames) snapshot() []string {
	e.t.Helper()
	var out []string
	for i, root := range []string{e.local, e.cloud, e.trash} {
		for _, p := range listTree(e.t, root) {
			if i != 0 || p != "My Music" {
				out = append(out, fmt.Sprintf("%d:%s", i, p))
			}
		}
	}
	return out
}

func (e *winNames) unchanged(before []string, step string) {
	e.t.Helper()
	if after := e.snapshot(); !slices.Equal(after, before) {
		e.t.Errorf("%s changed files:\n%v\nwas\n%v", step, after, before)
	}
}

// converged wants both sides alike, each of the contents once on each side and
// the trash holding only the contents of trashed.
func (e *winNames) converged(contents, trashed []string) {
	e.t.Helper()
	local := slices.DeleteFunc(listTree(e.t, e.local), func(p string) bool { return p == "My Music" })
	cloud := listTree(e.t, e.cloud)
	if !slices.Equal(local, cloud) {
		e.t.Errorf("the sides differ:\nlocal %v\ncloud %v", local, cloud)
	}
	count := func(list []string, content string) (n int) {
		for _, p := range list {
			if _, c, ok := strings.Cut(p, "="); ok && c == content {
				n++
			}
		}
		return n
	}
	for _, c := range contents {
		if n := count(local, c); n != 1 {
			e.t.Errorf("%q is %d times in the folder: %v", c, n, local)
		}
	}
	var trash []string
	for _, p := range listTree(e.t, e.trash) {
		if _, c, ok := strings.Cut(p, "="); ok {
			trash = append(trash, c)
		}
	}
	for _, c := range trash {
		if !slices.Contains(trashed, c) {
			e.t.Errorf("%q went to the trash", c)
		}
	}
	for _, c := range trashed {
		if !slices.Contains(trash, c) {
			e.t.Errorf("%q is not in the trash: %v", c, trash)
		}
	}
}

type nameCase struct {
	name    string
	cloud   []string          // folders of the cloud that keep capitals apart
	base    []string          // files both sides have; their content is their name
	music   bool              // the folder has the shortcut "My Music"
	bad     func(e *winNames) // the name that Windows cannot keep apart appears
	want    []string          // parts of the message
	fix     func(e *winNames) // what the user does
	added   []string          // files that bad put in, kept after the fix
	checked func(e *winNames) // after the link
}

func move(t *testing.T, root, from, to string) {
	t.Helper()
	if err := os.Rename(filepath.Join(root, filepath.FromSlash(from)), filepath.Join(root, filepath.FromSlash(to))); err != nil {
		t.Fatal(err)
	}
}

// besideShort makes an item of the cloud whose name is the short name of the
// folder long there. A real cloud has no short names, so long gets another one
// first. (Renaming it away is not enough: Windows would hand the long name back
// to an item made with the old short name.)
func besideShort(t *testing.T, root, long, item string) {
	t.Helper()
	if out, err := exec.Command("fsutil", "file", "setshortname", filepath.Join(root, long), "CLOUD~1").CombinedOutput(); err != nil {
		t.Fatalf("cannot set the short name of %s: %v: %s", long, err, out)
	}
	put(t, root, item)
}

// shortName is the 8.3 name Windows gave path.
func shortName(t *testing.T, path string) string {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	b := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetShortPathName(p, &b[0], uint32(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Base(windows.UTF16ToString(b[:n]))
}

var nameCases = []nameCase{
	{
		name: "two cloud files", cloud: []string{"Docs"}, base: []string{"Docs/Report.txt"},
		bad:   func(e *winNames) { put(e.t, e.cloud, "Docs/report.txt") },
		want:  []string{"in the cloud", `"Report.txt" and "report.txt"`, "/Docs"},
		fix:   func(e *winNames) { move(e.t, e.cloud, "Docs/report.txt", "Docs/report 2.txt") },
		added: []string{"Docs/report.txt"},
	},
	{
		name: "two cloud folders", base: []string{"Photos/p.jpg"},
		bad:   func(e *winNames) { put(e.t, e.cloud, "photos/q.jpg") },
		want:  []string{"in the cloud", `"Photos" and "photos"`},
		fix:   func(e *winNames) { move(e.t, e.cloud, "photos", "photos 2") },
		added: []string{"photos/q.jpg"},
	},
	{
		name: "a file spelled apart", base: []string{"Docs/a.txt"},
		bad:  func(e *winNames) { move(e.t, e.local, "Docs/a.txt", "Docs/A.txt") },
		want: []string{`"A.txt" on this computer and "a.txt" in the cloud`, "Give both the same spelling"},
		fix:  func(e *winNames) { move(e.t, e.cloud, "Docs/a.txt", "Docs/A.txt") },
	},
	{
		name: "a folder spelled apart",
		bad:  func(e *winNames) { move(e.t, e.cloud, "Docs", "DOCS") },
		want: []string{`"Docs" on this computer and "DOCS" in the cloud`},
		fix:  func(e *winNames) { move(e.t, e.local, "Docs", "DOCS") },
	},
	{
		name: "a short name", base: []string{"Long Folder Name/inner.txt"},
		checked: func(e *winNames) {
			if got := shortName(e.t, filepath.Join(e.local, "Long Folder Name")); got != "LONGFO~1" {
				e.t.Fatalf("short name %q", got)
			}
		},
		bad:   func(e *winNames) { besideShort(e.t, e.cloud, "Long Folder Name", "LONGFO~1/other.txt") },
		want:  []string{`"LONGFO~1" in the cloud as "Long Folder Name" on this computer`},
		fix:   func(e *winNames) { move(e.t, e.cloud, "LONGFO~1", "kept") },
		added: []string{"LONGFO~1/other.txt"},
	},
	{
		name: "the short name of a shortcut", music: true,
		bad:   func(e *winNames) { put(e.t, e.cloud, "MYMUSI~1/other song.txt") },
		want:  []string{`"MYMUSI~1"`, `as the Windows shortcut "My Music", which CloudFerry leaves out`},
		fix:   func(e *winNames) { move(e.t, e.cloud, "MYMUSI~1", "MyMusi old") },
		added: []string{"MYMUSI~1/other song.txt"},
	},
	{
		name:  "a short name not here yet",
		bad:   func(e *winNames) { put(e.t, e.cloud, "LONGRE~1.TXT", "Long Report Name.txt") },
		want:  []string{`Windows can give "Long Report Name.txt" the short name "LONGRE~1.TXT"`},
		fix:   func(e *winNames) { move(e.t, e.cloud, "LONGRE~1.TXT", "short one.txt") },
		added: []string{"Long Report Name.txt", "LONGRE~1.TXT"},
	},
}

// setUp puts the files of c and n more into the folder, and returns the
// contents both sides keep and the check that nothing went through the shortcut.
func (e *winNames) setUp(c nameCase, n int) (contents []string, untouched func(string)) {
	e.t.Helper()
	untouched = func(string) {}
	for _, d := range append([]string{"Docs"}, c.cloud...) {
		caseSensitive(e.t, filepath.Join(e.cloud, d))
	}
	files := slices.Clone(c.base)
	for i := range n {
		files = append(files, fmt.Sprintf("Docs/f%03d", i))
	}
	put(e.t, e.local, files...)
	if c.music {
		e.t.Setenv("USERPROFILE", filepath.Join(e.base, "profile"))
		_, untouched = musicJunction(e.t, &realEnv{local: e.local, runner: e.r})
	}
	return append(files, c.added...), untouched
}

func stopped(e *winNames, c nameCase, outcome engine.Outcome, message, step string) {
	e.t.Helper()
	if outcome != engine.DuplicateNames {
		e.t.Fatalf("%s: %v %q", step, outcome, message)
	}
	for _, w := range c.want {
		if !strings.Contains(message, w) {
			e.t.Errorf("%s: %q has no %q", step, message, w)
		}
	}
	e.t.Logf("%s: %s", step, message)
}

func nameSync(e *winNames, c nameCase) {
	e.linkNow()
	if c.checked != nil {
		c.checked(e)
	}
	c.bad(e)
	before := e.snapshot()
	for _, step := range []string{"run 1", "run 2"} {
		res := e.sync()
		stopped(e, c, res.Outcome, res.Message, step)
		if !res.Recheck {
			e.t.Errorf("%s: not looked at again by itself", step)
		}
		e.unchanged(before, step)
	}
	c.fix(e)
	res := e.sync()
	e.want(res, engine.OK, "after the fix")
	e.want(e.sync(), engine.OK, "the run after")
}

// nameLink is a link of a folder both sides have, the bad name appearing after
// a preview of the good state.
func nameLink(e *winNames, c nameCase) {
	p := e.preview()
	c.bad(e)
	for _, m := range []string{filepath.Join(e.local, MarkerName), filepath.Join(e.cloud, MarkerName)} {
		if err := os.Remove(m); err != nil {
			e.t.Fatal(err)
		}
	}
	before := e.snapshot()
	_, err := e.r.PreviewLink(context.Background(), e.linkReq())
	if err == nil {
		e.t.Fatal("the preview did not stop")
	}
	stopped(e, c, engine.DuplicateNames, err.Error(), "preview")
	e.unchanged(before, "preview")
	res := e.apply(p)
	stopped(e, c, res.Outcome, res.Message, "link")
	e.unchanged(before, "link")
	c.fix(e)
	e.linkNow()
	e.want(e.sync(), engine.OK, "the run after")
}

func nameRepair(e *winNames, c nameCase) {
	e.linkNow()
	if c.checked != nil {
		c.checked(e)
	}
	e.failListings()
	c.bad(e)
	if err := e.r.RepairListings(e.work); err != nil {
		e.t.Fatal(err)
	}
	before := e.snapshot()
	res := e.sync()
	stopped(e, c, res.Outcome, res.Message, "the run after the repair")
	e.unchanged(before, "the run after the repair")
	c.fix(e)
	e.want(e.sync(), engine.OK, "after the fix")
}

func TestWindowsNames(t *testing.T) {
	flows := []struct {
		name string
		run  func(*winNames, nameCase)
	}{
		{"sync", nameSync},
		{"first link", func(e *winNames, c nameCase) { e.mirror(); nameLink(e, c) }},
		{"re-link", func(e *winNames, c nameCase) {
			e.linkNow()
			if c.checked != nil {
				c.checked(e)
			}
			e.unlink()
			nameLink(e, c)
		}},
		{"repair", nameRepair},
	}
	for _, c := range nameCases {
		for _, f := range flows {
			for _, n := range []int{6, 100} {
				t.Run(fmt.Sprintf("%s/%s/%d files", c.name, f.name, n), func(t *testing.T) {
					e := newWinNames(t)
					contents, untouched := e.setUp(c, n)
					f.run(e, c)
					e.converged(contents, nil)
					untouched("at the end")
				})
			}
		}
	}
}

// Held files: a file that another program has open, shared with nobody (as
// Outlook holds its file) or for reading (as Word holds a document).

type heldCase struct {
	name string
	// change makes the run want the file and returns its path on this computer,
	// the contents both sides keep and those that go to the trash.
	change func(e *winNames) (path string, contents, trashed []string)
	// readShared says whether the run stops even when others may read the file.
	readShared bool
}

func changed(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(p, later, later); err != nil {
		t.Fatal(err)
	}
}

var heldCases = []heldCase{
	{name: "new here", change: func(e *winNames) (string, []string, []string) {
		put(e.t, e.local, "new.pst")
		return filepath.Join(e.local, "new.pst"), []string{"new.pst"}, nil
	}},
	{name: "changed in the cloud", readShared: true, change: func(e *winNames) (string, []string, []string) {
		changed(e.t, e.cloud, "Docs/f000", "theirs")
		return filepath.Join(e.local, "Docs", "f000"), []string{"theirs"}, []string{"Docs/f000"}
	}},
	{name: "changed here", change: func(e *winNames) (string, []string, []string) {
		changed(e.t, e.local, "Docs/f000", "ours")
		return filepath.Join(e.local, "Docs", "f000"), []string{"ours"}, nil
	}},
}

func TestWindowsHeldFiles(t *testing.T) {
	holds := map[string]func(t *testing.T, path string) func(){
		"shared with nobody": func(t *testing.T, path string) func() { return testutil.Unreadable(t, path) },
		"shared for reading": func(t *testing.T, path string) func() {
			return testutil.Unwritable(t, filepath.Dir(path), filepath.Base(path))
		},
	}
	for _, c := range heldCases {
		for how, hold := range holds {
			for _, flow := range []string{"sync", "first link", "re-link", "repair"} {
				for _, n := range []int{6, 100} {
					t.Run(fmt.Sprintf("%s/%s/%s/%d files", c.name, how, flow, n), func(t *testing.T) {
						e := newWinNames(t)
						var files []string
						for i := range n {
							files = append(files, fmt.Sprintf("Docs/f%03d", i))
						}
						put(t, e.local, files...)
						stops := how == "shared with nobody" || c.readShared
						var run func() engine.Result
						var path string
						var contents, trashed []string
						switch flow {
						case "sync", "repair":
							e.linkNow()
							if flow == "repair" {
								e.failListings()
							}
							path, contents, trashed = c.change(e)
							if flow == "repair" {
								if err := e.r.RepairListings(e.work); err != nil {
									t.Fatal(err)
								}
							}
							run = e.sync
						default:
							if flow == "re-link" {
								e.linkNow()
								e.unlink()
							} else {
								e.mirror()
							}
							path, contents, trashed = c.change(e)
							if flow == "first link" || flow == "re-link" {
								if c.name == "changed here" {
									trashed = []string{"Docs/f000"} // D-051: the older version of the cloud
								}
							}
							p := e.preview()
							run = func() engine.Result { return e.apply(p) }
						}
						for _, f := range files {
							if f != "Docs/f000" || c.name == "new here" {
								contents = append(contents, f)
							}
						}
						release := hold(t, path)
						first := run()
						if !stops {
							e.want(first, engine.OK, "a file that may be read")
							release()
							e.converged(contents, trashed)
							return
						}
						e.want(first, engine.Retryable, "while held")
						t.Logf("while held: %s", first.Message)
						if !strings.Contains(first.Message, "open in another program") || !strings.Contains(first.Message, filepath.Base(path)) {
							t.Errorf("message %q", first.Message)
						}
						e.want(run(), engine.Retryable, "again while held")
						if len(matches(t, e.work, "*.lst-err")) != 0 {
							t.Error("the listings were left aside")
						}
						release()
						e.want(run(), engine.OK, "after the file is closed")
						e.want(e.sync(), engine.OK, "the run after")
						e.converged(contents, trashed)
					})
				}
			}
		}
	}
}

// Through the daemon's own path a held file ends as a retry that heals once the
// file is closed: never as a pair that needs a new link.
func TestWindowsHeldFileThroughTheDaemon(t *testing.T) {
	e := newWinNames(t)
	put(t, e.local, "Docs/f000", "Docs/f001", "Docs/f002")
	e.linkNow()
	put(t, e.local, "new.pst") // the check cannot know it is held: bisync fails on it
	release := testutil.Unreadable(t, filepath.Join(e.local, "new.pst"))

	j, err := journal.Open(filepath.Join(t.TempDir(), "j.log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { j.Close() })
	eng := units.New(e.r) // as the daemon wraps the runner
	var mu sync.Mutex
	var results []engine.Result
	var states []syncer.State
	s, err := syncer.New(syncer.Config{Name: "p", Request: e.req(), Linked: true, Debounce: 100 * time.Millisecond,
		PollInterval: time.Second, BackoffMin: 200 * time.Millisecond, BackoffMax: time.Second,
		Repair: func(context.Context) error { return eng.RepairListings(e.work) },
		OnResult: func(r engine.Result, err error) {
			mu.Lock()
			defer mu.Unlock()
			results = append(results, r)
		},
		OnChange: func(st syncer.Status) {
			mu.Lock()
			defer mu.Unlock()
			states = append(states, st.State)
		},
	}, eng, j, make(chan watcher.Event))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	tries := func(o engine.Outcome) (n int) {
		mu.Lock()
		defer mu.Unlock()
		for _, r := range results {
			if r.Outcome == o {
				n++
			}
		}
		return n
	}
	waitFor(t, "four tries", func() bool { return tries(engine.Retryable) >= 4 })
	release()
	waitFor(t, "a good run", func() bool { return tries(engine.OK) >= 1 && s.Status().State == syncer.StateIdle })

	// A file of the cloud changed while this computer's copy is open.
	releaseOld := testutil.Unreadable(t, filepath.Join(e.local, "Docs", "f000"))
	changed(t, e.cloud, "Docs/f000", "theirs")
	before := tries(engine.Retryable)
	waitFor(t, "two more tries", func() bool { return tries(engine.Retryable) >= before+2 })
	good := tries(engine.OK)
	releaseOld()
	waitFor(t, "another good run", func() bool { return tries(engine.OK) > good && s.Status().State == syncer.StateIdle })

	mu.Lock()
	defer mu.Unlock()
	for i, r := range results {
		t.Logf("run %d: %v %q", i+1, r.Outcome, r.Message)
		if r.Outcome != engine.Retryable && r.Outcome != engine.OK {
			t.Errorf("run %d: %v %q", i+1, r.Outcome, r.Message)
		}
	}
	if slices.Contains(states, syncer.StateBlocked) {
		t.Errorf("states %v", states)
	}
	e.converged([]string{"theirs", "new.pst", "Docs/f001", "Docs/f002"}, []string{"Docs/f000"})
}

// A file opened after the check makes bisync fail; the listings are put back.
func TestWindowsFileOpenedAfterTheCheck(t *testing.T) {
	e := newWinNames(t)
	put(t, e.local, "Docs/f000", "Docs/f001")
	e.linkNow()
	changed(t, e.cloud, "Docs/f000", "theirs")
	var release func()
	e.r.afterCheck = func() { release = testutil.Unreadable(t, filepath.Join(e.local, "Docs", "f000")) }
	res := e.sync()
	e.r.afterCheck = nil
	e.want(res, engine.Retryable, "opened during the run")
	t.Logf("%s\n%s", res.Message, strings.Join(res.Log, "\n"))
	if !strings.Contains(res.Message, "part way") || len(matches(t, e.work, "*.lst-err")) != 0 || len(matches(t, e.work, heldName)) != 1 {
		t.Errorf("message %q, listings %v", res.Message, matches(t, e.work, "*.lst*"))
	}
	e.want(e.sync(), engine.Retryable, "still open")
	release()
	e.want(e.sync(), engine.OK, "closed")
	e.converged([]string{"theirs", "Docs/f001"}, []string{"Docs/f000"})
}

// The two ways a cloud looks to rclone: OneDrive is known not to tell capitals
// apart, Google Drive and iCloud Drive are taken to tell them apart. The folder
// behind both keeps them apart.
var gapClouds = map[string]func(e *winNames){
	"drive":   func(e *winNames) { e.dest = ":local,case_sensitive=true:" + e.cloud },
	"default": func(*winNames) {},
}

// others gives the folder n more files, and returns their contents.
func others(e *winNames, n int) []string {
	var names []string
	for i := range n {
		names = append(names, fmt.Sprintf("other%03d", i))
	}
	put(e.t, e.local, names...)
	return names
}

// stoppedLate wants a stopped link to have left all as it was at before, a
// snapshot, or to have come too late for a.txt: its old version then lies in the
// trash in full, and here the file is gone or has the version of the cloud. The
// cloud is not written either way. It reports whether the stop came too late.
func (e *winNames) stoppedLate(before []string) bool {
	e.t.Helper()
	after := e.snapshot()
	if slices.Equal(after, before) {
		return false
	}
	untouched := func(list []string) []string {
		return slices.DeleteFunc(slices.Clone(list), func(p string) bool {
			return strings.HasPrefix(p, "2:") || p == "0:a.txt=a.txt" || p == "0:a.txt=UPPER!" || p == "0:A.txt=UPPER!"
		})
	}
	var trashed []string
	for _, p := range after {
		if strings.HasPrefix(p, "2:") && !strings.HasSuffix(p, "/") {
			trashed = append(trashed, path.Base(p))
		}
	}
	if !slices.Equal(untouched(after), untouched(before)) || !slices.Equal(trashed, []string{"a.txt=a.txt"}) {
		e.t.Errorf("the stopped link changed files:\n%v\nwas\n%v", after, before)
	}
	return true
}

// A second spelling that arrives in the cloud after the check and before bisync
// stops the run or the link with nothing touched, on either side and with any
// change of this computer still waiting; only the stop of a first link can come
// too late (stoppedLate). The folder then heals as at any other time.
func TestWindowsSecondSpellingInTheGap(t *testing.T) {
	twin := func(e *winNames) { changed(e.t, e.cloud, "A.txt", "UPPER!") }
	rename := func(from, to string) func(*winNames) { return func(e *winNames) { move(e.t, e.cloud, from, to) } }
	edit := func(p string) func(*winNames) { return func(e *winNames) { changed(e.t, e.local, p, "mine") } }
	remove := func(e *winNames) {
		if err := os.Remove(filepath.Join(e.local, "a.txt")); err != nil {
			e.t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name   string
		file   string          // both sides have it, and the second spelling joins it
		before func(*winNames) // a change of this computer that waits for the run
		gap    func(*winNames)
		fix    func(*winNames) // the user gives the new item another name
		want   []string        // the contents after that, besides the other files
	}{
		{"a second file", "a.txt", nil, twin, rename("A.txt", "b.txt"), []string{"a.txt", "UPPER!"}},
		{"a second file, edited here", "a.txt", edit("a.txt"), twin, rename("A.txt", "b.txt"), []string{"mine", "UPPER!"}},
		{"a second file, deleted here", "a.txt", remove, twin, rename("A.txt", "b.txt"), []string{"UPPER!"}},
		{"a second folder, edited here", "Docs/a.txt", edit("Docs/a.txt"),
			func(e *winNames) { put(e.t, e.cloud, "docs/a.txt") }, rename("docs", "Old"), []string{"mine", "docs/a.txt"}},
	} {
		for cloud, set := range gapClouds {
			for _, n := range []int{8, 100} {
				t.Run(fmt.Sprintf("%s/%s/%d files", c.name, cloud, n), func(t *testing.T) {
					e := newWinNames(t)
					set(e)
					put(t, e.local, c.file)
					rest := others(e, n)
					e.linkNow()
					if c.before != nil {
						c.before(e)
					}
					var seen []string
					e.r.afterCheck = func() { c.gap(e); seen = e.snapshot() }
					res := e.sync()
					e.r.afterCheck = nil
					e.want(res, engine.DuplicateNames, "the run")
					if res.Message != appearedInSync || !res.Recheck {
						t.Errorf("%v %q", res.Recheck, res.Message)
					}
					e.unchanged(seen, "the stopped run")
					res = e.sync()
					e.want(res, engine.DuplicateNames, "the next run")
					if !strings.Contains(res.Message, "in the cloud: ") {
						t.Errorf("the next run names no pair: %q", res.Message)
					}
					e.unchanged(seen, "the next run")
					c.fix(e)
					e.want(e.sync(), engine.OK, "put right")
					e.converged(slices.Concat(c.want, rest), nil)
				})
			}
		}
	}
	// A first link writes no list before it copies, so its stop can come after
	// rclone has moved a file here out of the way. Both are right; the second is
	// also made to happen for certain, by a stop that cannot reach rclone.
	for cloud, set := range gapClouds {
		for _, tooLate := range []bool{false, true} {
			name := "first link/" + cloud
			if tooLate {
				name = "first link, stopped too late/" + cloud
			}
			t.Run(name, func(t *testing.T) {
				e := newWinNames(t)
				set(e)
				put(t, e.local, "a.txt")
				rest := others(e, 8)
				e.mirror()
				p := e.preview()
				var seen []string
				e.r.afterCheck = func() {
					twin(e)
					seen = e.snapshot()
					if tooLate {
						late(e)
					}
				}
				res := e.apply(p)
				e.r.afterCheck, e.r.RclonePath = nil, e.exe
				e.want(res, engine.DuplicateNames, "the link")
				if res.Message != appearedInLink {
					t.Errorf("%q", res.Message)
				}
				wrote := e.stoppedLate(seen)
				if tooLate && !wrote {
					t.Errorf("the late stop changed no file: %v", e.snapshot())
				}
				// rclone may have written the second spelling here already.
				named := "in the cloud: "
				if wrote {
					named = "two items with the same name"
				}
				if _, err := e.r.PreviewLink(context.Background(), e.linkReq()); err == nil || !strings.Contains(err.Error(), named) {
					t.Errorf("the next link: %v", err)
				}
				move(t, e.cloud, "A.txt", "b.txt")
				if wrote {
					spell(t, e.local, "A.txt", "a.txt")
				}
				e.linkNow()
				if !wrote {
					e.converged(slices.Concat([]string{"a.txt", "UPPER!"}, rest), nil)
					return
				}
				for _, v := range []string{"a.txt", "UPPER!"} {
					if !holdsContent(t, v, e.local, e.cloud, e.trash) {
						t.Errorf("linked again: %q is gone: %v", v, e.snapshot())
					}
				}
			})
		}
	}
}

// A spelling that changes after the check and before bisync loses no version: a
// file that would be replaced is in the trash or still there.
func TestWindowsNewSpellingInTheGap(t *testing.T) {
	there := func(e *winNames) { move(e.t, e.cloud, "a.txt", "A.txt") }
	here := func(e *winNames) { move(e.t, e.local, "a.txt", "A.txt") }
	edited := func(e *winNames) { changed(e.t, e.local, "a.txt", "mine") }
	theirs := func(e *winNames) { changed(e.t, e.cloud, "a.txt", "theirs") }
	oneDrive := func(e *winNames) {
		e.cloud = e.t.TempDir() // a plain folder of Windows
		e.dest = e.cloud
	}
	for _, c := range []struct {
		name   string
		before func(*winNames) // a change that waits for the run
		gap    func(*winNames)
		keep   []string // contents that must stay somewhere
	}{
		{"in the cloud", nil, there, []string{"a.txt"}},
		{"in the cloud, edited here", edited, there, []string{"mine"}},
		{"here", nil, here, []string{"a.txt"}},
		{"here, changed in the cloud", theirs, here, []string{"theirs", "a.txt"}},
	} {
		for cloud, set := range map[string]func(*winNames){"drive": gapClouds["drive"], "onedrive": oneDrive} {
			for _, n := range []int{8, 100} {
				t.Run(fmt.Sprintf("%s/%s/%d files", c.name, cloud, n), func(t *testing.T) {
					e := newWinNames(t)
					set(e)
					put(t, e.local, "a.txt")
					others(e, n)
					e.linkNow()
					if c.before != nil {
						c.before(e)
					}
					mine := func(root string) []string {
						return slices.DeleteFunc(listTree(t, root), func(p string) bool { return strings.HasPrefix(p, "other") })
					}
					kept := func(step string, res engine.Result) {
						t.Helper()
						t.Logf("%s: %v %q\n cloud %v\n local %v\n trash %v", step, res.Outcome, res.Message,
							mine(e.cloud), mine(e.local), listTree(t, e.trash))
						all := slices.Concat(listTree(t, e.local), listTree(t, e.cloud), listTree(t, e.trash))
						for _, v := range c.keep {
							if !slices.ContainsFunc(all, func(p string) bool { return strings.HasSuffix(p, "="+v) }) {
								t.Errorf("%s: the version %q is gone", step, v)
							}
						}
					}
					gapped := false
					e.r.afterCheck = func() { c.gap(e); gapped = true }
					res := e.sync()
					e.r.afterCheck = nil
					if !gapped {
						t.Fatalf("the run stopped before the gap: %q", res.Message)
					}
					kept("run 1", res)
					kept("run 2", e.sync())
					// The user spells it alike on both sides; a second file of the name
					// gets one of its own.
					for _, root := range []string{e.local, e.cloud} {
						has := func(name string) bool {
							return slices.ContainsFunc(mine(root), func(p string) bool { return strings.HasPrefix(p, name+"=") })
						}
						switch {
						case has("a.txt") && has("A.txt"):
							move(t, root, "a.txt", "second.txt")
						case has("a.txt"):
							move(t, root, "a.txt", "A.txt")
						}
					}
					res = e.sync()
					kept("spelled alike", res)
					if res.Outcome == engine.NeedsRelink { // the app offers it
						e.unlink()
						res = e.apply(e.preview())
						kept("linked again", res)
					}
					res = e.sync()
					kept("at last", res)
					e.want(res, engine.OK, "the folder heals")
				})
			}
		}
	}
}

// Windows keeps a "~" of a long name in its short name, which the check must know.
func TestWindowsShortNameKeepsATilde(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "my~file long.txt")
	short := shortName(t, filepath.Join(dir, "my~file long.txt"))
	if !shortOf(short, "my~file long.txt") || !shortPath.MatchString(short) {
		t.Errorf("short name %q", short)
	}
}

// The rules for the gap keep a file out in every spelling that NTFS takes for
// its name: none of the pairs of the disk is missing from theirs.
func TestWindowsRulesTakeEveryPairOfNTFS(t *testing.T) {
	pairs := 0
	for r := rune(0x20); r <= 0xffff; r++ {
		if utf16.IsSurrogate(r) {
			continue
		}
		name := string(r)
		if up := engine.FoldName(name); up != name {
			pairs++
			if ruleFold(up) != ruleFold(name) {
				t.Errorf("NTFS takes %+q and %+q for one name, the rules do not", name, up)
			}
		}
	}
	if pairs < 200 {
		t.Errorf("only %d pairs: the table of NTFS was not read", pairs)
	}
}

// What the check costs on a folder of 1000 files, and what it costs beside
// names that look alike, where rules take the place of ignoreCapitals.
func TestWindowsCostOfTheNameCheck(t *testing.T) {
	const files = 1000
	e := newWinNames(t)
	gapClouds["drive"](e)
	var names []string
	for i := range files {
		names = append(names, fmt.Sprintf("d%02d/file %03d.txt", i%20, i))
	}
	e.both(names...)
	e.linkNow()
	costOfTheCheck(e, files, "no such names")
	e.both(alikePairs["dotted I and i"]...)
	e.ran(e.sync(), "with the pair")
	costOfTheCheck(e, files, "with such names")
}

func costOfTheCheck(e *winNames, files int, what string) {
	t := e.t
	t.Helper()
	e.ran(e.sync(), "a run with nothing to do")
	const n = 3
	var listing, check, gap time.Duration
	var args, size int
	for range n {
		start := time.Now()
		list, _, stop, err := e.r.listNames(context.Background(), e.dest, e.filters)
		if err != nil || stop != nil {
			t.Fatal(stop, err)
		}
		listing += time.Since(start)
		start = time.Now()
		names, stop, err := checkNames(e.local, e.filters, list, engine.CarriesOn)
		if err != nil || stop != nil {
			t.Fatal(stop, err)
		}
		if held := heldFiles(e.local, e.work, list); len(held) != 0 {
			t.Fatal(held)
		}
		check += time.Since(start)
		start = time.Now()
		names.dest = e.dest
		more, _, remove, stop, err := e.r.gapArgs(context.Background(), e.local, e.filters, &names)
		if err != nil || stop != nil {
			t.Fatal(stop, err)
		}
		gap += time.Since(start)
		fi, err := os.Stat(more[len(more)-1])
		if err != nil {
			t.Fatal(err)
		}
		size, args = int(fi.Size()), len(more)
		remove()
	}
	start := time.Now()
	e.ran(e.sync(), "a run with nothing to do")
	t.Logf("%d files, %s: the listing %v, the comparison %v, the rules for the gap (%d KiB, %d arguments) %v, the whole run %v",
		files, what, listing/n, check/n, size/1024, args, gap/n, time.Since(start))
	if (listing+check)/n > 20*time.Second {
		t.Errorf("the check takes %v", (listing+check)/n)
	}
}

// A path that appears in the cloud after the check can open an item of this
// computer under which bisync does not know it: a short name, or other capitals
// of an ignored item. Nothing of this computer is written over, by a run or by a
// first link, and the next run stops on it as at any other time. What the user
// then does lets the folder go on without a re-link.
func TestWindowsOtherNamesInTheGap(t *testing.T) {
	short := func(e *winNames, long, item string) {
		besideShort(e.t, e.cloud, long, shortName(e.t, filepath.Join(e.local, long))+item)
	}
	rename := func(pairs ...string) func(*winNames) {
		return func(e *winNames) {
			for i := 0; i < len(pairs); i += 2 {
				move(e.t, e.cloud, pairs[i], pairs[i+1])
			}
		}
	}
	both := []bool{false, true} // a run, a first link
	for _, c := range []struct {
		name      string
		modes     []bool            // both if nil
		files     []string          // of this computer; their content is their name
		ignore    []string          // ignore patterns
		localOnly []string          // what the patterns keep on this computer
		music     bool              // the folder has the shortcut "My Music"
		edit      string            // changed here, waiting for the run
		gap       func(e *winNames) // what appears in the cloud after the check
		arrived   []string          // what it puts there
		stops     bool              // the run in whose gap it appears is stopped
		want      string            // part of the next run's stop
		fix       func(e *winNames)
		got       []string // what this computer has in the end, besides the other files
	}{
		{
			name: "a short name", files: []string{"Long Report Name.txt"},
			gap:     func(e *winNames) { short(e, "Long Report Name.txt", "") },
			arrived: []string{"LONGRE~1.TXT=LONGRE~1.TXT"},
			want:    `Windows opens "LONGRE~1.TXT" in the cloud as "Long Report Name.txt" on this computer`,
			fix:     rename("LONGRE~1.TXT", "kept.txt"),
			got:     []string{"Long Report Name.txt=Long Report Name.txt", "kept.txt=LONGRE~1.TXT"},
		},
		{
			name: "a short name of a file edited here", files: []string{"Long Report Name.txt"}, edit: "Long Report Name.txt",
			gap:     func(e *winNames) { short(e, "Long Report Name.txt", "") },
			arrived: []string{"LONGRE~1.TXT=LONGRE~1.TXT"},
			want:    `Windows opens "LONGRE~1.TXT" in the cloud`,
			fix:     rename("LONGRE~1.TXT", "kept.txt"),
			got:     []string{"Long Report Name.txt=mine", "kept.txt=LONGRE~1.TXT"},
		},
		{
			name: "a short name of a folder", files: []string{"Long Folder Name/inner.txt"},
			gap: func(e *winNames) {
				short(e, "Long Folder Name", "/inner.txt")
				put(e.t, e.cloud, "LONGFO~1/other.txt")
			},
			arrived: []string{"LONGFO~1/inner.txt=LONGFO~1/inner.txt", "LONGFO~1/other.txt=LONGFO~1/other.txt"},
			want:    `Windows opens "LONGFO~1" in the cloud as "Long Folder Name" on this computer`,
			fix:     rename("LONGFO~1", "kept"),
			got: []string{"Long Folder Name/inner.txt=Long Folder Name/inner.txt",
				"kept/inner.txt=LONGFO~1/inner.txt", "kept/other.txt=LONGFO~1/other.txt"},
		},
		{
			name: "the short name of a shortcut", music: true,
			gap:     func(e *winNames) { put(e.t, e.cloud, "MYMUSI~1/other song.txt") },
			arrived: []string{"MYMUSI~1/other song.txt=MYMUSI~1/other song.txt"},
			want:    `as the Windows shortcut "My Music", which CloudFerry leaves out`,
			fix:     rename("MYMUSI~1", "kept"),
			got:     []string{"kept/other song.txt=MYMUSI~1/other song.txt"},
		},
		{
			name: "ignored files in other capitals", files: []string{"secret.txt", "Docs/notes.txt"},
			ignore: []string{"secret.txt", "notes.txt"}, localOnly: []string{"secret.txt", "Docs/notes.txt"},
			gap:     func(e *winNames) { put(e.t, e.cloud, "Secret.txt", "Docs/Notes.txt") },
			arrived: []string{"Secret.txt=Secret.txt", "Docs/Notes.txt=Docs/Notes.txt"},
			want:    `"secret.txt" on this computer and "Secret.txt" in the cloud`,
			fix:     rename("Secret.txt", "theirs.txt", "Docs/Notes.txt", "Docs/theirs notes.txt"),
			got: []string{"secret.txt=secret.txt", "Docs/notes.txt=Docs/notes.txt",
				"theirs.txt=Secret.txt", "Docs/theirs notes.txt=Docs/Notes.txt"},
		},
		// The cloud has the ignored folder as an empty one: its second spelling stops
		// the run there.
		{
			name: "an ignored folder in other capitals", modes: []bool{false}, files: []string{"private/notes.txt"},
			ignore: []string{"private"},
			gap:    func(e *winNames) { put(e.t, e.cloud, "Private/notes.txt") }, stops: true,
			arrived: []string{"Private/notes.txt=Private/notes.txt"},
			want:    `in the cloud: "Private" and "private"`,
			fix:     rename("Private", "theirs"),
			got:     []string{"private/notes.txt=private/notes.txt", "theirs/notes.txt=Private/notes.txt"},
		},
		{
			name: "an ignored folder in other capitals", modes: []bool{true}, files: []string{"private/notes.txt"},
			ignore: []string{"private"}, localOnly: []string{"private"},
			gap:     func(e *winNames) { put(e.t, e.cloud, "Private/notes.txt") },
			arrived: []string{"Private/notes.txt=Private/notes.txt"},
			want:    `"private" on this computer and "Private" in the cloud`,
			fix:     rename("Private", "private"),
			got:     []string{"private/notes.txt=private/notes.txt"},
		},
	} {
		modes := c.modes
		if modes == nil {
			modes = both
		}
		for _, link := range modes {
			for cloud, set := range gapClouds {
				for _, n := range []int{8, 100} {
					t.Run(fmt.Sprintf("%s/first link %v/%s/%d_files", c.name, link, cloud, n), func(t *testing.T) {
						e := newWinNames(t)
						set(e)
						put(t, e.local, c.files...)
						contents := others(e, n)
						untouched := func(string) {}
						if c.music {
							t.Setenv("USERPROFILE", filepath.Join(e.base, "profile"))
							_, untouched = musicJunction(t, &realEnv{local: e.local, runner: e.r})
						}
						if err := WriteFilters(e.filters, append([]string{".cloudferry-*", "*.partial", "*.tmp"}, c.ignore...)); err != nil {
							t.Fatal(err)
						}
						if link {
							e.mirror()
							for _, p := range c.localOnly {
								if err := os.RemoveAll(filepath.Join(e.cloud, p)); err != nil {
									t.Fatal(err)
								}
							}
						} else {
							e.linkNow()
							e.want(e.sync(), engine.OK, "a run with nothing to do")
						}
						if c.edit != "" {
							changed(t, e.local, c.edit, "mine")
						}
						has := func(root string, want []string, step string) {
							t.Helper()
							tree := listTree(t, root)
							for _, w := range want {
								if !slices.Contains(tree, w) {
									t.Errorf("%s: no %q in %v", step, w, tree)
								}
							}
						}
						// A first link saves the older version of a file edited here (D-051).
						var trashed []string
						if link && c.edit != "" {
							trashed = []string{c.edit}
						}
						onlySaved := func(step string) {
							t.Helper()
							for _, p := range listTree(t, e.trash) {
								if _, content, ok := strings.Cut(p, "="); ok && !slices.Contains(trashed, content) {
									t.Errorf("%s: %q went to the trash", step, p)
								}
							}
						}

						var p engine.Preview
						if link {
							p = e.preview()
						}
						before := listTree(t, e.local)
						e.r.afterCheck = func() { c.gap(e) }
						gapped := engine.OK
						if c.stops {
							gapped = engine.DuplicateNames
						}
						if link {
							e.want(e.apply(p), gapped, "the link with the path in the gap")
						} else {
							e.want(e.sync(), gapped, "the run with the path in the gap")
						}
						e.r.afterCheck = nil
						if after := listTree(t, e.local); !slices.Equal(after, before) {
							t.Errorf("this computer changed:\n%v\nwas\n%v", after, before)
						}
						untouched("the run with the path in the gap")
						onlySaved("the run with the path in the gap")
						has(e.cloud, c.arrived, "the cloud")

						state := e.snapshot()
						res := e.sync()
						if res.Outcome != engine.DuplicateNames || !strings.Contains(res.Message, c.want) {
							t.Fatalf("the next run: %v %q, want %q", res.Outcome, res.Message, c.want)
						}
						t.Log(res.Message)
						e.unchanged(state, "the stop")

						c.fix(e)
						e.want(e.sync(), engine.OK, "after the fix")
						has(e.local, c.got, "this computer")
						if c.ignore == nil {
							for _, g := range c.got {
								_, content, _ := strings.Cut(g, "=")
								contents = append(contents, content)
							}
							e.converged(contents, trashed)
						}
						untouched("after the fix")
						onlySaved("after the fix")
						state = e.snapshot()
						e.want(e.sync(), engine.OK, "one run more")
						e.unchanged(state, "one run more")
					})
				}
			}
		}
	}
}
