package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/testutil"
)

// SAFETY: fake HOME, private alias remote on a temp dir (homeModeEnv).
// Pre-release QA (v1.0): modes of everything CloudFerry writes.

// Everything CloudFerry writes outside the user's sync folders must be private:
// directories 0700, files 0600 (config, state, journal, history, failed-link
// logs, filters, socket). The trash holds the user's own files, which keep
// their own mode inside 0700 run directories, so only its directories count.
func TestPreReleaseOwnFilesArePrivate(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read any file")
	}
	e, _ := homeModeEnv(t)
	bad := filepath.Join(e.home, "Documents", "locked.txt")
	e.put(t, filepath.Join(e.home, "Documents"), "locked.txt", "x")
	restore := testutil.Unreadable(t, bad)
	stop, sock := e.startDaemon(t)
	cl := &api.Client{SocketPath: sock}
	pv, err := cl.HomeFolderPreview("t", "Documents")
	if err != nil {
		t.Fatal(err)
	}
	if note := applyHome(t, cl, "Documents", pv.Token); note == "" { // a failed link leaves failed-*/rclone.log
		t.Fatal("link of an unreadable file succeeded")
	}
	restore()
	pv, _ = cl.HomeFolderPreview("t", "Documents")
	if note := applyHome(t, cl, "Documents", pv.Token); note != "" {
		t.Fatal(note)
	}
	e.put(t, filepath.Join(e.home, "Documents"), "a.txt", "changed") // something for the trash / history
	_ = cl.Sync("t")
	time.Sleep(2 * time.Second)
	stop()
	for _, top := range []string{filepath.Join(e.root, "xc"), filepath.Join(e.root, "xs"), filepath.Join(e.root, "xd"), filepath.Dir(e.run)} {
		trashDir := filepath.Join(e.root, "xd", "cloudferry", "trash")
		filepath.WalkDir(top, func(p string, d fs.DirEntry, err error) error {
			if err != nil || p == top {
				return nil
			}
			// Windows has no mode bits (Go makes them up): there a file is
			// private by the folder of the user's profile that holds it.
			if runtime.GOOS == "windows" {
				return nil
			}
			fi, _ := d.Info()
			inTrash := strings.HasPrefix(p, trashDir+string(filepath.Separator))
			switch {
			case d.IsDir() && fi.Mode().Perm()&0o077 != 0:
				t.Errorf("directory %s is %v, want 0700", p, fi.Mode().Perm())
			case !d.IsDir() && !inTrash && fi.Mode().Perm()&0o077 != 0 && !strings.Contains(d.Name(), ".lst"): // .lst: rclone's own listings, inside 0700 dirs
				t.Errorf("file %s is %v, want 0600", p, fi.Mode().Perm())
			}
			return nil
		})
	}
}

// A damaged history database and a damaged journal must not stop the daemon or
// lose data; a damaged unit state stops that pair with a message naming the
// file, and nothing moves.
func TestPreReleaseCorruptFilesAtStart(t *testing.T) {
	e, cloud := homeModeEnv(t)
	state := filepath.Join(e.root, "xs", "cloudferry")
	os.MkdirAll(filepath.Join(state, "journal"), 0o700)
	os.WriteFile(filepath.Join(state, "history.db"), []byte("this is not a database\x00\x01\x02"), 0o600)
	os.WriteFile(filepath.Join(state, "journal", "t.jsonl"), []byte("{garbage\n\x00\x00\xff not json\n"), 0o600)
	stop, sock := e.startDaemon(t)
	cl := &api.Client{SocketPath: sock}
	if l, err := cl.HomeFolders("t"); err != nil || !l.HomeMode {
		t.Fatalf("%+v %v", l, err)
	}
	if a, _ := filepath.Glob(filepath.Join(state, "history.db.corrupt-*")); len(a) == 0 {
		t.Error("the damaged history was not set aside")
	}
	if !strings.Contains(e.logs.String(), "history file was unusable") {
		t.Errorf("no message about the history:\n%s", e.logs.String())
	}
	pv, err := cl.HomeFolderPreview("t", "Documents")
	if err != nil {
		t.Fatal(err)
	}
	if note := applyHome(t, cl, "Documents", pv.Token); note != "" {
		t.Fatal(note)
	}
	stop()
	// now the unit state is damaged: the pair is refused at start, nothing moves
	before := exists(filepath.Join(cloud, "Other"))
	us := filepath.Join(state, "engine", "t", "units", "state.json")
	if err := os.WriteFile(us, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	lb := &lockedBuf{}
	done := make(chan int, 1)
	go func() { done <- runDaemon(t.Context(), []string{"--config", e.cfg}, lb, lb) }()
	select {
	case code := <-done:
		if code == 0 || !strings.Contains(lb.String(), "state.json") {
			t.Errorf("code %d, output:\n%s", code, lb.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the daemon keeps running with a damaged unit state")
	}
	if exists(filepath.Join(cloud, "Other")) != before || !exists(filepath.Join(e.home, "Other", "o.txt")) {
		t.Error("data moved or was lost")
	}
}

// The units state of a home mode pair vanishes while the daemon runs (a user
// deletes it): the engine must not fall back to a whole-pair sync of ~.
func TestPreReleaseHomeModeLostUnitStateNeverSyncsHome(t *testing.T) {
	e, cloud := homeModeEnv(t)
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	pv, err := cl.HomeFolderPreview("t", "Documents")
	if err != nil {
		t.Fatal(err)
	}
	if note := applyHome(t, cl, "Documents", pv.Token); note != "" {
		t.Fatal(note)
	}
	if err := os.Remove(filepath.Join(e.root, "xs", "cloudferry", "engine", "t", "units", "state.json")); err != nil {
		t.Fatal(err)
	}
	e.put(t, filepath.Join(e.home, "Documents"), "after.txt", "x")
	if err := cl.Sync("t"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second)
	for _, p := range []string{"Other", "Pictures", ".ssh", ".bashrc", "top.txt", "Trips"} {
		if exists(filepath.Join(cloud, p)) && p != "Trips" {
			t.Errorf("%s reached the cloud after the unit state was lost", p)
		}
	}
	for _, p := range []string{filepath.Join(e.home, "Trips"), filepath.Join(e.home, "Documents", "a.txt"), filepath.Join(e.home, "Other", "o.txt"), filepath.Join(e.home, ".ssh", "id")} {
		if p == filepath.Join(e.home, "Trips") {
			if exists(p) {
				t.Errorf("%s appeared in ~", p)
			}
			continue
		}
		if !exists(p) {
			t.Errorf("%s was lost", p)
		}
	}
}

// After a cancelled link nothing treats the folder as linked: a normal sync
// runs no bisync for it, and a restart does not either (a half-linked unit
// would otherwise be synced with stale listings).
func TestPreReleaseCancelledLinkIsInertUntilRelinked(t *testing.T) {
	e, cloud := homeModeEnv(t)
	hold, logf := slowRclone(t, e)
	stop, sock := e.startDaemon(t)
	cl := &api.Client{SocketPath: sock}
	previewApply(t, cl, "Documents")
	waitCond(t, "rclone to run", func() bool { return strings.Contains(logText(logf), "link=1") })
	if _, err := cl.HomeFolderCancel("t", "Documents"); err != nil {
		t.Fatal(err)
	}
	if st, _ := waitLinkEnd(t, cl, "Documents"); st != "off" {
		t.Fatalf("state %s", st)
	}
	os.Remove(hold)
	_ = cl.Sync("t")
	time.Sleep(2 * time.Second)
	stop()
	stop2, _ := e.startDaemon(t)
	defer stop2()
	time.Sleep(2 * time.Second)
	if n := strings.Count(logText(logf), "start"); n != 1 {
		t.Errorf("a bisync ran for a cancelled link (%d starts):\n%s", n, logText(logf))
	}
	if exists(filepath.Join(cloud, "Documents", "a.txt")) || exists(filepath.Join(e.home, "Documents", "c.txt")) {
		t.Error("files moved although the link was cancelled")
	}
	sj, err := os.ReadFile(filepath.Join(e.root, "xs", "cloudferry", "engine", "t", "units", "state.json"))
	if err == nil && strings.Contains(string(sj), `"on": true`) {
		t.Errorf("unit state says on after a cancel:\n%s", sj)
	}
}

// Apply needs the token of the last preview of that very folder (I1/I4 spirit):
// a token from another folder's preview is refused, and a token for an
// off folder is refused after a daemon restart (tokens are not kept).
func TestPreReleaseLinkTokenIsPerFolderAndNotKept(t *testing.T) {
	e, _ := homeModeEnv(t)
	stop, sock := e.startDaemon(t)
	cl := &api.Client{SocketPath: sock}
	pd, err := cl.HomeFolderPreview("t", "Documents")
	if err != nil {
		t.Fatal(err)
	}
	pp, err := cl.HomeFolderPreview("t", "Pictures")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.HomeFolderApply("t", "Pictures", pd.Token); err == nil || !errors.Is(err, api.ErrConflict) {
		t.Errorf("Pictures applied with Documents' token: %v", err)
	}
	if _, err := cl.HomeFolderApply("t", "Documents", ""); err == nil {
		t.Error("empty token accepted")
	}
	stop()
	stop2, sock2 := e.startDaemon(t)
	defer stop2()
	cl = &api.Client{SocketPath: sock2}
	if _, err := cl.HomeFolderApply("t", "Pictures", pp.Token); err == nil {
		t.Error("a token from before a restart was accepted")
	}
	if exists(filepath.Join(e.home, "..", "rem", "CF", "Pictures", "p.jpg")) {
		t.Error("Pictures was linked without an accepted preview")
	}
}

// HOME and every CloudFerry directory on paths with spaces and non-ASCII
// characters (config, state, data, trash, filters, work dirs; the runtime dir stays short for the socket path limit): link,
// sync both ways, and a delete that goes to the trash.
func TestPreReleaseOddHomePath(t *testing.T) {
	e := newTestEnv(t)
	e.needRclone(t)
	odd := filepath.Join(e.root, "Dä Hôme 日本", "my user")
	for _, k := range []string{"", "c", "s", "d"} {
		if err := os.MkdirAll(filepath.Join(odd, k), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e.home = odd
	t.Setenv("HOME", odd)
	t.Setenv("USERPROFILE", odd)
	testHome(t, odd)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(odd, "c", "cfg dir"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(odd, "s", "stäte"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(odd, "d", "dàta"))
	body := fmt.Sprintf("[daemon]\nrclone_config = %q", e.rc) + "\nauto_start = false\n\n[[pair]]\nname = \"t\"\nhome_mode = true\nprovider = \"icloud\"\nremote = \"testremote\"\nremote_path = \"CF\"\ndebounce = \"1s\"\nmax_wait = \"2s\"\n"
	if err := os.WriteFile(e.cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cloud := filepath.Join(e.remote, "CF")
	os.MkdirAll(filepath.Join(odd, "Dokumente ü"), 0o755)
	os.MkdirAll(filepath.Join(cloud, "Dokumente ü"), 0o755)
	e.put(t, filepath.Join(odd, "Dokumente ü"), "Größe 1.txt", "one")
	e.put(t, filepath.Join(odd, "Dokumente ü"), "gone.txt", "bye")
	e.put(t, filepath.Join(cloud, "Dokumente ü"), "vom cloud é.txt", "cloud")
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	pv, err := cl.HomeFolderPreview("t", "Dokumente ü")
	if err != nil {
		t.Fatal(err)
	}
	if note := applyHome(t, cl, "Dokumente ü", pv.Token); note != "" {
		t.Fatal(note)
	}
	if !exists(filepath.Join(cloud, "Dokumente ü", "Größe 1.txt")) || !exists(filepath.Join(odd, "Dokumente ü", "vom cloud é.txt")) {
		t.Fatal("files did not cross")
	}
	if err := os.Remove(filepath.Join(cloud, "Dokumente ü", "gone.txt")); err != nil { // deleted on another device
		t.Fatal(err)
	}
	_ = cl.Sync("t")
	waitCond(t, "the cloud delete to reach home", func() bool { return !exists(filepath.Join(odd, "Dokumente ü", "gone.txt")) })
	// the sync adopts rclone's trash run when it ends: wait for it
	waitCond(t, "the deleted file in the trash", func() bool {
		got, _ := filepath.Glob(filepath.Join(odd, "d", "dàta", "cloudferry", "trash", "t", "*", "Dokumente ü", "gone.txt"))
		return len(got) == 1
	})
}

// "cloudferry link" must never link the whole home folder: a home mode pair
// that the daemon has not started yet has no unit state, so the engine sees
// whole mode. KNOWN FAILING if the link is accepted (cmd_link.go: no HomeMode
// refusal; initHomeMode only runs at daemon start). Also the one-shot
// "cloudferry sync" must not do it.
func TestPreReleaseCLILinkRefusesHomeModePair(t *testing.T) {
	e, cloud := homeModeEnv(t)
	code, out, errs := e.cf("link", "--yes", "t")
	if code == 0 {
		t.Errorf("cloudferry link accepted a home mode pair:\n%s\n%s", out, errs)
	}
	for _, p := range []string{".ssh", ".bashrc", "Other", "Pictures", "Documents/a.txt", "top.txt"} {
		if exists(filepath.Join(cloud, p)) {
			t.Errorf("%s was uploaded by the CLI link of a home mode pair", p)
		}
	}
}
