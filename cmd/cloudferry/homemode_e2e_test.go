package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// SAFETY: fake HOME and a local-directory "cloud" behind a private alias remote.
func homeModeEnv(t *testing.T) (e *testEnv, cloud string) {
	e = newTestEnv(t)
	e.needRclone(t)
	body := fmt.Sprintf("[daemon]\nrclone_config = %q\nauto_start = false\n\n[[pair]]\nname = \"t\"\nhome_mode = true\nprovider = \"icloud\"\nremote = \"testremote\"\nremote_path = \"CF\"\ndebounce = \"1s\"\nmax_wait = \"2s\"\n", e.rc)
	if err := os.WriteFile(e.cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cloud = filepath.Join(e.remote, "CF")
	h := e.home
	for _, f := range []string{"Documents/a.txt", "Other/o.txt", "Other/.hid", ".ssh/id", ".bashrc", "top.txt", "Pictures/p.jpg"} {
		os.MkdirAll(filepath.Dir(filepath.Join(h, f)), 0o755)
		os.WriteFile(filepath.Join(h, f), []byte("L:"+f), 0o644)
	}
	os.MkdirAll(filepath.Join(cloud, "Documents"), 0o755)
	os.WriteFile(filepath.Join(cloud, "Documents", "c.txt"), []byte("cloud"), 0o644)
	os.MkdirAll(filepath.Join(cloud, "Trips"), 0o755)
	os.WriteFile(filepath.Join(cloud, "Trips", "t.txt"), []byte("trip"), 0o644)
	return e, cloud
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

// End to end through the API: only the chosen folder and the top-level files move.
func TestHomeModeEndToEndOnlyChosenDataMoves(t *testing.T) {
	e, cloud := homeModeEnv(t)
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	// before anything is switched on, a sync moves nothing
	if err := cl.Sync("t"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	for _, p := range []string{filepath.Join(cloud, "Other"), filepath.Join(cloud, "top.txt"), filepath.Join(cloud, ".ssh"), filepath.Join(e.home, "Trips")} {
		if exists(p) {
			t.Fatalf("%s moved before the user chose anything", p)
		}
	}
	l, err := cl.HomeFolders("t")
	if err != nil || !l.HomeMode {
		t.Fatalf("%+v %v", l, err)
	}
	for _, f := range l.Folders {
		if strings.HasPrefix(f.Name, ".") || f.State != "off" {
			t.Fatalf("listed %+v", f)
		}
	}
	// hidden / bogus names are refused
	for _, n := range []string{".ssh", "..", "a/b", ".local"} {
		if _, err := cl.HomeFolderPreview("t", n); err == nil {
			t.Errorf("preview of %q accepted", n)
		}
	}
	pv, err := cl.HomeFolderPreview("t", "Documents")
	if err != nil || pv.Token == "" {
		t.Fatalf("preview: %+v %v", pv, err)
	}
	if exists(filepath.Join(e.home, "Documents", "c.txt")) || exists(filepath.Join(cloud, "Documents", "a.txt")) {
		t.Fatal("preview moved files")
	}
	if _, err := cl.HomeFolderApply("t", "Documents", "bogus"); err == nil {
		t.Fatal("apply with a wrong token accepted")
	}
	if note := applyHome(t, cl, "Documents", pv.Token); note != "" {
		t.Fatal(note)
	}
	fpv, err := cl.HomeFilesPreview("t")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.HomeFilesApply("t", fpv.Token); err != nil {
		t.Fatal(err)
	}
	if st, note := waitLinkEnd(t, cl, ""); st != "on" {
		t.Fatalf("files: %s %s", st, note)
	}
	e.put(t, filepath.Join(e.home, "Documents"), "new.txt", "n")
	e.put(t, filepath.Join(e.home, "Other"), "x.txt", "x")
	if err := cl.Sync("t"); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "new.txt in the cloud", func() bool { return exists(filepath.Join(cloud, "Documents", "new.txt")) })
	for _, c := range []struct {
		p    string
		want bool
	}{
		{filepath.Join(cloud, "Documents", "a.txt"), true}, {filepath.Join(e.home, "Documents", "c.txt"), true},
		{filepath.Join(cloud, "top.txt"), true},
		{filepath.Join(cloud, "Other"), false}, {filepath.Join(cloud, "Pictures"), false}, {filepath.Join(cloud, ".ssh"), false},
		{filepath.Join(cloud, ".bashrc"), false}, {filepath.Join(e.home, "Trips"), false},
	} {
		if exists(c.p) != c.want {
			t.Errorf("%s exists=%v want %v", c.p, !c.want, c.want)
		}
	}
	// the generic whole-pair / folder-mode endpoints must not work on a home mode pair
	if _, err := cl.LinkPreview("t"); err == nil {
		t.Error("whole-pair link preview of ~ accepted")
	}
	if _, err := cl.FoldersDisable("t", []string{"Other", "Pictures", "Trips"}); err == nil {
		t.Error("FoldersDisable (turn into a whole pair of ~) accepted on a home mode pair")
	}
	if st, err := cl.Pair("t"); err != nil || !st.HomeMode {
		t.Fatal(err)
	}
	if !exists(filepath.Join(e.home, "Other", "x.txt")) || !exists(filepath.Join(e.home, ".ssh", "id")) {
		t.Error("local data lost")
	}
}

// The generic folder-mode endpoints (D-040) must refuse a home mode pair: they
// switch on ~/<X> without the per-run home checks (Home == ""), and FolderOff
// with remove_local would move the user's ~/<X> into the trash.
// KNOWN FAILING until the daemon refuses them (QA V1-4/V1-5, finding 1).
func TestHomeModeRefusesGenericFolderAPI(t *testing.T) {
	e, _ := homeModeEnv(t)
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	pv, err := cl.FolderPreview("t", "Pictures")
	if err != nil {
		return // refused: good
	}
	if _, err := cl.FolderApply("t", "Pictures", pv.Token); err != nil {
		return
	}
	_, offErr := cl.FolderOff("t", "Pictures", true)
	t.Errorf("generic folders switch-on accepted on a home mode pair; remove-local err=%v, ~/Pictures still there=%v", offErr, exists(filepath.Join(e.home, "Pictures")))
}

// V1-1 bug: a first link that rclone aborts (here: one file it cannot read)
// ended as "NeedsRepair" with no hint of the cause, no log and no history.
// Now the real error is in the message, the failed-* dir, the journal and the
// history; nothing is lost, and a retry after the fix works.
func TestHomeModeFailedLinkSaysWhy(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read any file")
	}
	e, cloud := homeModeEnv(t)
	bad := filepath.Join(e.home, "Documents", "locked.txt")
	e.put(t, filepath.Join(e.home, "Documents"), "locked.txt", "secret")
	if err := os.Chmod(bad, 0); err != nil {
		t.Fatal(err)
	}
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	pv, err := cl.HomeFolderPreview("t", "Documents")
	if err != nil {
		t.Fatal(err)
	}
	note := applyHome(t, cl, "Documents", pv.Token)
	if note == "" {
		t.Fatal("the link of a folder with an unreadable file succeeded")
	}
	err = errors.New(note)
	for _, want := range []string{"rclone said", "permission denied", "locked.txt", "No file was deleted"} {
		if !strings.Contains(note, want) {
			t.Errorf("message lacks %q: %v", want, err)
		}
	}
	// rclone's log is kept next to the failed state
	logs, _ := filepath.Glob(filepath.Join(e.root, "xs", "cloudferry", "engine", "t", "units", "*", "failed-*", "rclone.log"))
	if len(logs) != 1 {
		t.Fatalf("rclone.log files: %v (err %v)", logs, err)
	}
	if b, _ := os.ReadFile(logs[0]); !strings.Contains(string(b), "permission denied") {
		t.Errorf("rclone.log: %s", b)
	}
	if j := e.logs.String(); !strings.Contains(j, "first link failed") || !strings.Contains(j, "permission denied") || !strings.Contains(j, "folder=Documents") {
		t.Errorf("journal has no WARN with the rclone error:\n%s", j)
	}
	waitCond(t, "the failure in the history", func() bool {
		es, _, _ := cl.History(api.HistoryFilter{Pair: "t", Kind: "error", Q: "permission denied"})
		return len(es) == 1 && es[0].Path == "Documents" && es[0].Op == "link"
	})
	// nothing was lost, the folder is still off, and a normal sync does not touch it
	if b, _ := os.ReadFile(filepath.Join(e.home, "Documents", "a.txt")); string(b) != "L:Documents/a.txt" {
		t.Error("local file changed")
	}
	if err := cl.Sync("t"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	if l, err := cl.HomeFolders("t"); err != nil {
		t.Fatal(err)
	} else {
		for _, f := range l.Folders {
			if f.Name == "Documents" && f.State != "off" {
				t.Errorf("Documents is %q after a failed link", f.State)
			}
		}
	}
	// after the file is readable, the same switch-on works from a fresh start
	if err := os.Chmod(bad, 0o644); err != nil {
		t.Fatal(err)
	}
	pv, err = cl.HomeFolderPreview("t", "Documents")
	if err != nil {
		t.Fatal(err)
	}
	if note := applyHome(t, cl, "Documents", pv.Token); note != "" {
		t.Fatal(note)
	}
	if !exists(filepath.Join(cloud, "Documents", "locked.txt")) || !exists(filepath.Join(cloud, "Documents", "a.txt")) {
		t.Error("files missing in the cloud after the retry")
	}
}

// waitLinkEnd waits until the first link of a home folder ("" = the files in
// the home folder) is neither queued nor linking and returns its state and note.
func waitLinkEnd(t *testing.T, cl *api.Client, folder string) (state, note string) {
	t.Helper()
	waitCond(t, "the link of "+folder+" to end", func() bool {
		l, err := cl.HomeFolders("t")
		if err != nil {
			return false
		}
		state, note = "", ""
		if folder == "" && l.RootFiles != nil {
			state, note = l.RootFiles.State, l.RootFiles.Note
		}
		for _, f := range l.Folders {
			if folder != "" && f.Name == folder {
				state, note = f.State, f.Note
			}
		}
		return state == "on" || state == "off"
	})
	return state, note
}

// applyHome posts the apply and waits for the background link; "" if it ended on.
func applyHome(t *testing.T, cl *api.Client, folder, token string) string {
	t.Helper()
	if _, err := cl.HomeFolderApply("t", folder, token); err != nil {
		t.Fatal(err)
	}
	st, note := waitLinkEnd(t, cl, folder)
	if st == "on" {
		return ""
	}
	if note == "" {
		l, _ := cl.HomeFolders("t")
		note = fmt.Sprintf("off without a note: %+v", l)
	}
	return note
}
