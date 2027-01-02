package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// SAFETY: every test uses the fake HOME and the local-directory "cloud" of
// homeModeEnv (alias remote testremote:); never a real remote.

// linkedDocs starts the daemon and switches ~/Documents on (check and link).
func linkedDocs(t *testing.T, e *testEnv) (*api.Client, func() int) {
	t.Helper()
	stop, sock := e.startDaemon(t)
	cl := &api.Client{SocketPath: sock}
	pv, err := cl.HomeFolderPreview("t", "Documents")
	if err != nil {
		t.Fatal(err)
	}
	if note := applyHome(t, cl, "Documents", pv.Token); note != "" {
		t.Fatal(note)
	}
	return cl, stop
}

func unitLists(e *testEnv) []string {
	l, _ := filepath.Glob(filepath.Join(e.root, "xs", "cloudferry", "engine", "t", "units", "f-*", "*.lst*"))
	return l
}

func cfgHas(t *testing.T, e *testEnv, want string) bool {
	t.Helper()
	b, err := os.ReadFile(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(string(b), want)
}

// setIntent writes a rename intent into the pair state file (a crash).
func setIntent(t *testing.T, e *testEnv, old, nw string) {
	t.Helper()
	m := map[string]any{}
	if b, err := os.ReadFile(e.statePath()); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	m["cloud_move"] = map[string]string{"old": old, "new": nw, "step": "moving"}
	b, _ := json.Marshal(m)
	if err := os.MkdirAll(filepath.Dir(e.statePath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.statePath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Happy path: the cloud folder is renamed, the listings follow it, the next
// sync runs without a resync and changes nothing else.
func TestCloudFolderRenameKeepsRecords(t *testing.T) {
	e, cloud := homeModeEnv(t)
	cl, stop := linkedDocs(t, e)
	defer stop()
	if len(unitLists(e)) == 0 {
		t.Fatal("no listings after the link")
	}
	p, err := cl.CloudFolderRename("t", "CF2")
	if err != nil {
		t.Fatal(err)
	}
	if p.CloudFolder != "CF2" || p.Paused {
		t.Errorf("pair after rename: %+v", p)
	}
	if exists(cloud) || !exists(filepath.Join(e.remote, "CF2", "Documents", "c.txt")) {
		t.Error("the cloud folder was not renamed with its content")
	}
	if !cfgHas(t, e, `remote_path = "CF2"`) {
		t.Error("remote_path not saved")
	}
	for _, f := range unitLists(e) {
		if !strings.Contains(f, "CF2") {
			t.Errorf("listing not moved: %s", f)
		}
	}
	if st, err := readState(e.statePath()); err != nil || st.CloudMove != nil {
		t.Errorf("intent not cleared: %+v %v", st, err)
	}
	e.put(t, filepath.Join(e.home, "Documents"), "new.txt", "n")
	if err := cl.Sync("t"); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "new.txt in the renamed folder", func() bool { return exists(filepath.Join(e.remote, "CF2", "Documents", "new.txt")) })
	waitCond(t, "an OK sync", func() bool { p, _ := cl.Pair("t"); return p.Outcome == "OK" })
	l, _ := cl.HomeFolders("t")
	for _, f := range l.Folders {
		if f.Name == "Documents" && f.State != "on" {
			t.Errorf("Documents is %s after the rename", f.State)
		}
	}
	if m, _ := filepath.Glob(filepath.Join(e.home, "Documents", "*conflict*")); len(m) > 0 {
		t.Errorf("conflict copies: %v", m)
	}
	if !exists(filepath.Join(e.home, "Documents", "c.txt")) || !exists(filepath.Join(e.remote, "CF2", "Documents", "a.txt")) {
		t.Error("a file went missing")
	}
}

// A name that exists in the cloud (also in other capitals), the same name and
// a name inside the current folder are refused; nothing moves.
func TestCloudFolderRenameRefusals(t *testing.T) {
	e, cloud := homeModeEnv(t)
	os.MkdirAll(filepath.Join(e.remote, "Taken"), 0o755)
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	for _, n := range []string{"taken", "Taken", "CF", "cf", "CF/sub", "../x", "/abs"} {
		if _, err := cl.CloudFolderRename("t", n); err == nil {
			t.Errorf("rename to %q accepted", n)
		}
	}
	if _, err := cl.CloudFolderRename("t", "taken"); !errors.Is(err, api.ErrConflict) {
		t.Errorf("existing target: %v", err)
	}
	if !exists(filepath.Join(cloud, "Documents", "c.txt")) || !cfgHas(t, e, `remote_path = "CF"`) {
		t.Error("something changed after refusals")
	}
}

// fakeNoDirMoveRclone is the real rclone for a cloud that cannot move a folder
// in one step.
func fakeNoDirMoveRclone(f fakeRun) {
	if slices.Contains(f.args, "features") {
		fmt.Println(`{"Features":{"DirMove":false}}`)
		return
	}
	f.passOn()
}

// Without a one-step server-side directory move, rename is refused with its own code.
func TestCloudFolderRenameUnsupported(t *testing.T) {
	e, cloud := homeModeEnv(t)
	rc, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("rclone is not installed")
	}
	bin := t.TempDir()
	fakeProgram(t, bin, "rclone", fakeSpec{Kind: "noDirMove", P: map[string]string{"real": rc}})
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	_, err = cl.CloudFolderRename("t", "CF2")
	if !errors.Is(err, api.ErrRenameUnsupported) || !strings.Contains(err.Error(), "Use another folder") {
		t.Fatalf("err = %v", err)
	}
	if !exists(cloud) || exists(filepath.Join(e.remote, "CF2")) {
		t.Error("the cloud changed")
	}
}

// Crash after the move, before remote_path was saved: a restart finishes it.
func TestCloudFolderCrashAfterMoveIsFinished(t *testing.T) {
	e, cloud := homeModeEnv(t)
	_, stop := linkedDocs(t, e)
	stop()
	if err := os.Rename(cloud, filepath.Join(e.remote, "CF2")); err != nil {
		t.Fatal(err)
	}
	setIntent(t, e, "CF", "CF2")
	stop2, sock := e.startDaemon(t)
	defer stop2()
	cl := &api.Client{SocketPath: sock}
	p, err := cl.Pair("t")
	if err != nil || p.CloudFolder != "CF2" || p.CloudFolderNote != "" || p.Paused {
		t.Fatalf("pair: %+v %v", p, err)
	}
	if !cfgHas(t, e, `remote_path = "CF2"`) {
		t.Error("remote_path not saved by the restart")
	}
	for _, f := range unitLists(e) {
		if !strings.Contains(f, "CF2") {
			t.Errorf("listing not moved: %s", f)
		}
	}
	if st, _ := readState(e.statePath()); st.CloudMove != nil {
		t.Error("intent still set")
	}
	e.put(t, filepath.Join(e.home, "Documents"), "after.txt", "x")
	if err := cl.Sync("t"); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "after.txt in CF2", func() bool { return exists(filepath.Join(e.remote, "CF2", "Documents", "after.txt")) })
}

// Crash before the move: rolled back, old name kept, syncing as before.
// Both folders present: the pair stays paused and cannot be resumed.
func TestCloudFolderCrashBeforeMoveRollsBackAndAmbiguityPauses(t *testing.T) {
	e, cloud := homeModeEnv(t)
	setIntent(t, e, "CF", "CF2")
	stop, sock := e.startDaemon(t)
	cl := &api.Client{SocketPath: sock}
	p, err := cl.Pair("t")
	if err != nil || p.CloudFolder != "CF" || p.Paused || p.CloudFolderNote != "" {
		t.Fatalf("rolled back pair: %+v %v", p, err)
	}
	if st, _ := readState(e.statePath()); st.CloudMove != nil {
		t.Error("intent not cleared")
	}
	stop()
	os.MkdirAll(filepath.Join(e.remote, "CF2"), 0o755)
	setIntent(t, e, "CF", "CF2")
	stop, sock = e.startDaemon(t)
	defer stop()
	cl = &api.Client{SocketPath: sock}
	p, err = cl.Pair("t")
	if err != nil || !p.Paused || !strings.Contains(p.CloudFolderNote, "Both") {
		t.Fatalf("ambiguous pair: %+v %v", p, err)
	}
	restart := "then restart CloudFerry" + onWindows("", " (sign out of Windows and in again)") + ". Nothing syncs"
	if !strings.Contains(p.CloudFolderNote, restart) {
		t.Errorf("%q, want %q", p.CloudFolderNote, restart)
	}
	if _, err := cl.Resume("t"); !errors.Is(err, api.ErrConflict) {
		t.Errorf("resume with a pending rename: %v", err)
	}
	if !exists(filepath.Join(cloud, "Documents", "c.txt")) {
		t.Error("cloud content changed")
	}
	stop()
	setIntent(t, e, "Gone", "Lost")
	stop, sock = e.startDaemon(t)
	defer stop()
	if p, err = (&api.Client{SocketPath: sock}).Pair("t"); err != nil || !strings.Contains(p.CloudFolderNote, "Neither") || !strings.Contains(p.CloudFolderNote, restart) {
		t.Errorf("neither folder: %+v %v, want %q", p, err, restart)
	}
}

// waitChecked waits until Documents shows "checked" and returns it.
func waitChecked(t *testing.T, cl *api.Client) api.HomeFolderInfo {
	t.Helper()
	var f api.HomeFolderInfo
	waitCond(t, "Documents to be checked", func() bool {
		l, _ := cl.HomeFolders("t")
		for _, x := range l.Folders {
			if x.Name == "Documents" {
				f = x
			}
		}
		return f.State == "checked" && f.Check != nil && f.Check.Result != nil
	})
	return f
}

// Switch to a new folder: created, the folder is checked again, the old cloud
// folder and the local files are untouched.
func TestCloudFolderSwitchToNewFolder(t *testing.T) {
	e, cloud := homeModeEnv(t)
	cl, stop := linkedDocs(t, e)
	defer stop()
	p, err := cl.CloudFolderSwitch("t", "Fresh")
	if err != nil || p.CloudFolder != "Fresh" {
		t.Fatalf("%+v %v", p, err)
	}
	if !exists(filepath.Join(e.remote, "Fresh")) || !cfgHas(t, e, `remote_path = "Fresh"`) {
		t.Error("new folder or config missing")
	}
	f := waitChecked(t, cl)
	if f.Check.Result.UploadCount == 0 {
		t.Errorf("check result: %+v", f.Check.Result)
	}
	for _, c := range []string{filepath.Join(cloud, "Documents", "c.txt"), filepath.Join(cloud, "Documents", "a.txt"), filepath.Join(e.home, "Documents", "a.txt"), filepath.Join(e.home, "Documents", "c.txt")} {
		if !exists(c) {
			t.Errorf("%s is gone", c)
		}
	}
	if m, _ := filepath.Glob(filepath.Join(e.remote, "Fresh", "Documents", "[^.]*")); len(m) != 0 {
		t.Errorf("the check uploaded files: %v", m)
	}
}

// Switch to an existing folder with content: the check reports the downloads,
// nothing is deleted on either side.
func TestCloudFolderSwitchToExistingFolder(t *testing.T) {
	e, cloud := homeModeEnv(t)
	cl, stop := linkedDocs(t, e)
	defer stop()
	other := filepath.Join(e.remote, "Other2", "Documents")
	os.MkdirAll(other, 0o755)
	e.put(t, other, "remote-only.txt", "r")
	if _, err := cl.CloudFolderSwitch("t", "Other2"); err != nil {
		t.Fatal(err)
	}
	f := waitChecked(t, cl)
	if f.Check.Result.DownloadCount != 1 || !strings.Contains(strings.Join(f.Check.Result.Downloads, ","), "remote-only.txt") {
		t.Errorf("check result: %+v", f.Check.Result)
	}
	if !exists(filepath.Join(other, "remote-only.txt")) || !exists(filepath.Join(e.home, "Documents", "a.txt")) || !exists(filepath.Join(cloud, "Documents", "c.txt")) {
		t.Error("a file was deleted")
	}
}

func TestSetRemotePathText(t *testing.T) {
	in := "[daemon]\nx = 1\n\n[[pair]]\nname = \"a\"\nremote_path = \"A\"\n\n[[pair]]\nname = \"b\"\n[[pair]]\nname = \"c\"\nremote_path='C'\n"
	got := setRemotePathText(in, 1, "New Name")
	if !strings.Contains(got, "[[pair]]\nremote_path = \"New Name\"\nname = \"b\"\n[[pair]]") || !strings.Contains(got, "remote_path = \"A\"") || !strings.Contains(got, "remote_path='C'") {
		t.Errorf("got:\n%s", got)
	}
	got = setRemotePathText(in, 2, "Z")
	if !strings.Contains(got, "remote_path = \"Z\"\n") || strings.Contains(got, "'C'") {
		t.Errorf("got:\n%s", got)
	}
}
