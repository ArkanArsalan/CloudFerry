package watcher

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/fsnotify/fsnotify"
	"golang.org/x/sys/windows"
)

func (h *harness) path(rel string) string { return filepath.Join(h.root, filepath.FromSlash(rel)) }

func (h *harness) rename(from, to string) {
	h.t.Helper()
	if err := os.Rename(h.path(from), h.path(to)); err != nil {
		h.t.Fatal(err)
	}
}

// settle makes a last change, waits for its event and takes whatever else is
// there, so that h.seen holds everything reported so far.
func (h *harness) settle() {
	h.t.Helper()
	name := fmt.Sprintf("settle-%d", len(h.seen))
	h.write(name, "x")
	h.expect(OpCreate, name, 10*time.Second)
	time.Sleep(200 * time.Millisecond)
	for len(h.w.Events()) > 0 {
		h.seen = append(h.seen, <-h.w.Events())
	}
}

// quiet fails for every event of one of the folders or of anything inside it.
func (h *harness) quiet(folders ...string) {
	h.t.Helper()
	for _, ev := range h.seen {
		for _, f := range folders {
			if ev.Path == f || strings.HasPrefix(ev.Path, f+"/") {
				h.t.Errorf("event for %q: %+v", f, ev)
			}
		}
	}
}

func newRoot(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "root")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

// startWatcher runs a watcher that the test has set up itself.
func startWatcher(t *testing.T, w *Watcher) *harness {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	h := &harness{t: t, w: w, root: w.root, cancel: cancel, done: make(chan error, 1)}
	go func() { h.done <- w.Run(ctx) }()
	t.Cleanup(cancel)
	time.Sleep(200 * time.Millisecond)
	return h
}

func junction(t *testing.T, link, target string) {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
}

func TestWindowsFoldersCanBeRenamedAndDeleted(t *testing.T) {
	h := start(t, nil)
	h.mkdir("a/b/c")
	h.write("a/b/c/f", "x")
	h.expect(OpCreate, "a/b/c/f", 5*time.Second)
	h.settle()

	h.rename("a/b", "a/x")
	h.expect(OpRemove, "a/b", 5*time.Second)
	h.expect(OpCreate, "a/x", 5*time.Second)
	h.expect(OpCreate, "a/x/c/f", 5*time.Second)

	if err := os.RemoveAll(h.path("a/x")); err != nil {
		t.Fatal(err)
	}
	h.expect(OpRemove, "a/x", 5*time.Second)
	h.write("a/after", "x")
	h.expect(OpCreate, "a/after", 5*time.Second)
}

func TestWindowsBufferOverflowIsReported(t *testing.T) {
	h := start(t, nil)
	long := strings.Repeat("n", 100)
	// Nothing reads the events meanwhile, so more changes pile up than the
	// event channel and the 64 KB buffer hold.
	for i := range 5000 {
		h.write(fmt.Sprintf("%s%d", long, i), "")
	}
	h.expect(OpOverflow, "", 30*time.Second)
	h.settle() // the watcher goes on
}

func TestWindowsIgnoredAndSkippedFoldersAreQuiet(t *testing.T) {
	root := newRoot(t)
	for _, d := range []string{"cache/deep", "mnt/deep"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w, err := New(root, []string{"cache"})
	if err != nil {
		t.Fatal(err)
	}
	w.SkipMount = func(p string) bool { return filepath.Base(p) == "mnt" || filepath.Base(p) == "later" }
	h := startWatcher(t, w)

	h.write("cache/f", "x")
	h.write("cache/deep/f", "x")
	h.write("mnt/f", "x")
	h.write("mnt/deep/f", "x")
	h.mkdir("later/deep")
	h.write("later/deep/f", "x")
	h.settle()
	h.quiet("cache", "mnt", "later")

	// Once it is not skipped any more it is watched again.
	h.rename("later", "plain")
	h.expect(OpCreate, "plain/deep/f", 5*time.Second)
	h.write("plain/deep/g", "x")
	h.expect(OpCreate, "plain/deep/g", 5*time.Second)
}

func TestWindowsJunctionTargetIsNotWatched(t *testing.T) {
	outside := t.TempDir()
	root := newRoot(t)
	junction(t, filepath.Join(root, "early"), outside)
	h := startAt(t, root, nil)
	junction(t, h.path("late"), outside)
	h.expect(OpCreate, "late", 5*time.Second)
	if err := os.MkdirAll(filepath.Join(outside, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "sub", "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.settle()
	for _, ev := range h.seen {
		if strings.HasPrefix(ev.Path, "early/") || strings.HasPrefix(ev.Path, "late/") {
			t.Errorf("a junction was followed: %+v", ev)
		}
	}
}

func TestWindowsShallowReportsOnlyDirectEntries(t *testing.T) {
	root := newRoot(t)
	if err := os.MkdirAll(filepath.Join(root, "old", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	w, err := NewShallow(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := startWatcher(t, w)
	h.write("old/inside.txt", "x")
	h.write("old/deep/inside.txt", "x")
	h.settle()
	h.quiet("old")
}

func TestWindowsAFolderIsNotWritten(t *testing.T) {
	h := start(t, nil)
	h.mkdir("sub/deeper")
	h.expect(OpCreate, "sub/deeper", 5*time.Second)
	h.settle()
	h.seen = nil
	h.write("sub/deeper/f", "x")
	h.settle()
	for _, ev := range h.seen {
		if ev.Path == "sub" || ev.Path == "sub/deeper" {
			t.Errorf("event for a folder whose content changed: %+v", ev)
		}
	}
}

func TestWindowsEventsCarryTheRealSpelling(t *testing.T) {
	h := start(t, nil)
	h.mkdir("Sub Folder")
	h.write("Sub Folder/MixedCase.txt", "x")
	h.expect(OpCreate, "Sub Folder/MixedCase.txt", 5*time.Second)
	h.settle()
	h.seen = nil
	h.write("SUB FOLDER/mixedcase.TXT", "more")
	h.expect(OpWrite, "Sub Folder/MixedCase.txt", 5*time.Second)
	h.settle()
	for _, ev := range h.seen {
		if ev.Path != "Sub Folder/MixedCase.txt" && strings.EqualFold(ev.Path, "Sub Folder/MixedCase.txt") {
			t.Errorf("another spelling: %+v", ev)
		}
	}
}

func TestWindowsCaseOnlyRenameOfAFolder(t *testing.T) {
	h := start(t, nil)
	h.mkdir("dir")
	h.write("dir/f", "x")
	h.expect(OpCreate, "dir/f", 5*time.Second)
	h.settle()
	h.seen = nil
	h.rename("dir", "Dir")
	h.expect(OpCreate, "Dir/f", 5*time.Second)
	h.settle()
	for _, ev := range h.seen {
		if ev.Op == OpCreate && (ev.Path == "dir" || strings.HasPrefix(ev.Path, "dir/")) {
			t.Errorf("the old spelling was reported as created: %+v", ev)
		}
	}
}

func shortPath(t *testing.T, p string) string {
	t.Helper()
	in, err := windows.UTF16PtrFromString(p)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]uint16, windows.MAX_LONG_PATH)
	if _, err := windows.GetShortPathName(in, &out[0], uint32(len(out))); err != nil {
		t.Fatal(err)
	}
	return windows.UTF16ToString(out)
}

func TestWindowsShortNamesAreNeverReported(t *testing.T) {
	h := start(t, nil)
	const rel = "a very long folder name/a very long file name.txt"
	h.mkdir("a very long folder name")
	h.write(rel, "x")
	h.expect(OpCreate, rel, 5*time.Second)
	short := shortPath(t, h.path(rel))
	if !strings.Contains(filepath.Base(short), "~") {
		t.Log("this drive makes no 8.3 names: nothing to expand")
		return
	}
	h.settle()

	h.seen = nil
	if err := os.WriteFile(short, []byte("more"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.expect(OpWrite, rel, 5*time.Second)
	if err := os.Remove(short); err != nil {
		t.Fatal(err)
	}
	h.settle()
	removed := false
	for _, ev := range h.seen {
		if strings.Contains(ev.Path, "~") {
			t.Errorf("a short name was reported: %+v", ev)
		}
		removed = removed || ev.Op == OpOverflow || ev.Op == OpRemove && ev.Path == rel
	}
	if !removed {
		t.Errorf("the removal was lost: %v", h.seen)
	}
}

func TestWindowsRootRenamed(t *testing.T) {
	h := start(t, nil)
	moved := h.root + "-moved"
	if err := os.Rename(h.root, moved); err != nil {
		t.Fatal(err)
	}
	h.expect(OpOverflow, "", 5*time.Second)
	select {
	case err := <-h.done:
		if err == nil {
			t.Error("Run returned nil after the root was renamed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return")
	}
	if err := os.RemoveAll(moved); err != nil {
		t.Errorf("the folder is still held: %v", err)
	}
}

func TestWindowsStopWhileFilesChange(t *testing.T) {
	for range 20 {
		h := start(t, nil)
		stop, stopped := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(stopped)
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
					_ = os.WriteFile(h.path(fmt.Sprintf("f%d", i%50)), []byte("x"), 0o644)
				}
			}
		}()
		time.Sleep(10 * time.Millisecond)
		h.cancel()
		select {
		case err := <-h.done:
			if err != nil {
				t.Errorf("Run: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Run did not return")
		}
		close(stop)
		<-stopped
		if err := os.RemoveAll(h.root); err != nil {
			t.Fatalf("the folder is still held: %v", err)
		}
	}
}

// notify builds the FILE_NOTIFY_INFORMATION data of one read.
func notify(records ...record) []byte {
	var out []byte
	for i, r := range records {
		name := utf16.Encode([]rune(r.name))
		entry := binary.LittleEndian.AppendUint32(nil, 0)
		entry = binary.LittleEndian.AppendUint32(entry, r.action)
		entry = binary.LittleEndian.AppendUint32(entry, uint32(2*len(name)))
		for _, c := range name {
			entry = binary.LittleEndian.AppendUint16(entry, c)
		}
		for len(entry)%4 != 0 {
			entry = append(entry, 0)
		}
		if i < len(records)-1 {
			binary.LittleEndian.PutUint32(entry, uint32(len(entry)))
		}
		out = append(out, entry...)
	}
	return out
}

func TestWindowsDecode(t *testing.T) {
	want := []record{{windows.FILE_ACTION_ADDED, `a\bc`}, {windows.FILE_ACTION_MODIFIED, "d"}}
	data := notify(want...)
	if got, ok := decode(data); !ok || !slices.Equal(got, want) {
		t.Errorf("decode = %v, %v, want %v", got, ok, want)
	}
	// Nothing, which is how Windows says that changes were lost, and data
	// that does not add up.
	bad := map[string][]byte{
		"empty":     nil,
		"cut":       data[:len(data)-4],
		"header":    data[:8],
		"long name": binary.LittleEndian.AppendUint32(make([]byte, 8), 100),
		"bad next":  append(binary.LittleEndian.AppendUint32(nil, 4), data[4:]...),
	}
	for name, d := range bad {
		if got, ok := decode(d); ok {
			t.Errorf("%s: decoded as %v", name, got)
		}
	}
}

func TestWindowsLooksShort(t *testing.T) {
	for _, name := range []string{"PROGRA~1", "TE1234~1.TXT", "A~12.C", "ÄBCDEF~1"} {
		if !looksShort(name) {
			t.Errorf("%q: not short", name)
		}
	}
	for _, name := range []string{"", "file.txt", "~$report.docx", "~$a.doc", "~WRD0001.tmp", "name~", "a long name~1", "LONGNAME~1", "A~1.HTML", "A~1.TAR.GZ",
		// Windows makes short names in upper case and without spaces.
		"photo~1.jpg", "PHOTO~1.jpg", "Progra~1", "MY PIC~1.JPG"} {
		if looksShort(name) {
			t.Errorf("%q: short", name)
		}
	}
}

// A name that cannot be expanded is a lost change, never a short name.
func TestWindowsNamesThatCannotBeExpanded(t *testing.T) {
	s := &winSource{root: t.TempDir()}
	for _, r := range []record{
		{windows.FILE_ACTION_ADDED, "GONE~1"},
		{windows.FILE_ACTION_MODIFIED, `GONE~1\f`},
		{windows.FILE_ACTION_REMOVED, "GONE~1.TXT"},
		{windows.FILE_ACTION_RENAMED_OLD_NAME, `GONE~1\f`},
		{99, "f"},
	} {
		if ev, err := s.event(r); !errors.Is(err, fsnotify.ErrEventOverflow) {
			t.Errorf("%+v: %+v, %v, want an overflow", r, ev, err)
		}
	}
	// A removed short name is not looked up even if it now leads somewhere.
	if err := os.WriteFile(filepath.Join(s.root, "KEPT~1"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.event(record{windows.FILE_ACTION_REMOVED, "KEPT~1"}); !errors.Is(err, fsnotify.ErrEventOverflow) {
		t.Errorf("removal of a short name: %v", err)
	}
	for _, name := range []string{"~$report.docx", "photo~1.jpg"} {
		ev, err := s.event(record{windows.FILE_ACTION_REMOVED, name})
		if err != nil || ev.Name != filepath.Join(s.root, name) {
			t.Errorf("a long name with a tilde: %+v, %v", ev, err)
		}
	}
}

// A failed or empty read reaches the watcher as "unknown changes".
func TestWindowsLostReadIsOverflow(t *testing.T) {
	src, _, errs, err := newSource(false)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	go src.(*winSource).deliver(nil, true)
	select {
	case err := <-errs:
		if !errors.Is(err, fsnotify.ErrEventOverflow) {
			t.Errorf("got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing delivered")
	}
}

// Run ends, loudly, when the source cannot go on.
func TestWindowsFailedReadEndsRun(t *testing.T) {
	w, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 1)
	errs <- fmt.Errorf("%w: it broke", errSourceEnded)
	done := make(chan error, 1)
	go func() { done <- w.loop(context.Background(), nil, errs) }()
	select {
	case err := <-done:
		if !errors.Is(err, errSourceEnded) {
			t.Errorf("loop = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("loop goes on")
	}
	if ev := <-w.Events(); ev.Op != OpOverflow {
		t.Errorf("got %+v", ev)
	}
}

// The kernel writes into these while probe reads, so they are not on a stack.
var (
	probeOv  windows.Overlapped
	probeBuf [notifyBufSize]byte
)

// probe returns what Windows itself reports below dir while change runs.
func probe(t *testing.T, dir string, change func()) []record {
	t.Helper()
	h, err := openPath(dir, windows.FILE_LIST_DIRECTORY, windows.FILE_FLAG_OVERLAPPED)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	ready, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(ready)
	issue := func() {
		probeOv = windows.Overlapped{HEvent: ready}
		if err := windows.ReadDirectoryChanges(h, &probeBuf[0], uint32(len(probeBuf)), true, notifyMask, nil, &probeOv, 0); err != nil {
			t.Fatal(err)
		}
	}
	issue()
	change()
	var records []record
	var n uint32
	for {
		which, err := windows.WaitForSingleObject(ready, 500)
		if err != nil {
			t.Fatal(err)
		}
		if which != windows.WAIT_OBJECT_0 {
			break
		}
		if err := windows.GetOverlappedResult(h, &probeOv, &n, false); err != nil {
			t.Fatal(err)
		}
		got, ok := decode(probeBuf[:n])
		if !ok {
			t.Fatal("lost changes")
		}
		records = append(records, got...)
		issue()
	}
	_ = windows.CancelIoEx(h, &probeOv)
	_ = windows.GetOverlappedResult(h, &probeOv, &n, true)
	return records
}

// looksShort takes a name with lower-case letters for a long one. That holds
// only if Windows reports a short name in upper case (or the long name) even
// when a program used it in lower case.
func TestWindowsShortNamesAreReportedInUpperCase(t *testing.T) {
	root := newRoot(t)
	folder := filepath.Join(root, "a very long folder name")
	file := filepath.Join(folder, "a very long file name.txt")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	shortFile, shortFolder := strings.ToLower(shortPath(t, file)), strings.ToLower(shortPath(t, folder))
	if !strings.Contains(filepath.Base(shortFile), "~") || !strings.Contains(filepath.Base(shortFolder), "~") {
		t.Log("this drive makes no 8.3 names: nothing to probe")
		return
	}
	records := probe(t, root, func() {
		if err := os.WriteFile(shortFile, []byte("more"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(shortFolder, "new.txt"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(shortFile); err != nil {
			t.Fatal(err)
		}
	})
	t.Logf("used %q and %q, reported %v", shortFile, shortFolder, records)
	if len(records) == 0 {
		t.Fatal("nothing reported")
	}
	for _, r := range records {
		for _, part := range strings.Split(r.name, `\`) {
			if strings.Contains(part, "~") && part != strings.ToUpper(part) {
				t.Errorf("reported as typed: %q", r.name)
			}
		}
	}
}

// Without the \\?\ form Windows reads "a." and "a " as "a", here a folder.
func TestWindowsAFileNamedLikeAFolderPlusADot(t *testing.T) {
	root := newRoot(t)
	if err := os.Mkdir(filepath.Join(root, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	names := []string{"a.", "a "}
	exact := func(name string) string { return `\\?\` + root + `\` + name }
	for _, name := range names {
		if err := os.WriteFile(exact(name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		// Before the test folder is removed, which cannot name these.
		t.Cleanup(func() { _ = os.Remove(exact(name)) })
	}
	h := startAt(t, root, nil)
	for _, name := range names {
		if err := os.WriteFile(exact(name), []byte("more"), 0o644); err != nil {
			t.Fatal(err)
		}
		h.expect(OpWrite, name, 5*time.Second)
	}
}

// Without the volume of the root, no folder inside it could be told apart from
// a mounted one: the watcher refuses instead of leaving them all out.
func TestWindowsRootOfAnUnknownVolumeIsRefused(t *testing.T) {
	root := newRoot(t)
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	// "Synchronize" denied: the folder is still there, but cannot be opened.
	denyFolder(t, root, "(S)")
	fi, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := deviceOf(root, fi); !ok || got != unknownVolume {
		t.Fatalf("deviceOf = %#x, %v, want an unknown volume", got, ok)
	}
	for name, open := range map[string]func(string, []string) (*Watcher, error){"New": New, "NewShallow": NewShallow} {
		w, err := open(root, nil)
		if w != nil || err == nil || !strings.Contains(err.Error(), "cannot tell which drive holds "+root) {
			t.Errorf("%s = %v, %v, want a refusal", name, w, err)
		}
	}
}
