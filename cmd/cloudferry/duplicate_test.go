package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/syncer"
)

func TestDuplicatePlaceFollowsThePairsProvider(t *testing.T) {
	old := engine.CaseBlind
	t.Cleanup(func() { engine.CaseBlind = old })
	engine.CaseBlind = false // as on a system that tells capitals apart
	a := &app{resolvedCfg: &config.Config{Pairs: []config.Pair{
		{Name: "i", Provider: "icloud", Remote: "cf-i"}, {Name: "o", Provider: "onedrive", Remote: "cf-o.onedrive"},
		{Name: "g", Provider: "gdrive", Remote: "cf-g.drive"}, {Name: "r", Provider: "rclone", Remote: "mine"},
	}}}
	for dest, want := range map[string]string{
		"cf-i:Folder": "", "cf-o.onedrive:Folder/Sub": "", "cf-g.drive:Folder": "Google Drive folder",
		"mine:x": "cloud folder", "unknown:x": "cloud folder", "/local/dir": "cloud folder",
	} {
		if got := a.duplicatePlace(dest); got != want {
			t.Errorf("%s: %q", dest, got)
		}
	}
	// Where capitals do not tell names apart, these clouds have duplicates too.
	engine.CaseBlind = true
	for dest, want := range map[string]string{"cf-i:Folder": "iCloud Drive folder", "cf-o.onedrive:Folder/Sub": "OneDrive folder"} {
		if got := a.duplicatePlace(dest); got != want {
			t.Errorf("%s: %q", dest, got)
		}
	}
}

func TestFoldsCapitalsFollowsThePairsProvider(t *testing.T) {
	a := &app{resolvedCfg: &config.Config{Pairs: []config.Pair{
		{Name: "i", Provider: "icloud", Remote: "cf-i"}, {Name: "o", Provider: "onedrive", Remote: "cf-o.onedrive"},
		{Name: "g", Provider: "gdrive", Remote: "cf-g.drive"}, {Name: "r", Provider: "rclone", Remote: "mine"},
	}}}
	for dest, want := range map[string]bool{
		"cf-i:Folder": true, "cf-o.onedrive:Folder/Sub": true, "cf-g.drive:Folder": false,
		"mine:x": false, "unknown:x": false, "/local/dir": false,
	} {
		if got := a.foldsCapitals(dest); got != want {
			t.Errorf("%s: %v", dest, got)
		}
	}
}

// On Windows a link can stop for a name before the marker is written: the note
// claims a marker only where there is one.
func TestNotLinkedNoteNamesTheMarkerOnlyIfWritten(t *testing.T) {
	old := engine.CaseBlind
	t.Cleanup(func() { engine.CaseBlind = old })
	local := t.TempDir()
	claims := func() bool {
		var b strings.Builder
		notLinkedNote(&b, config.Pair{Name: "t", Remote: "r", RemotePath: "C"}, local, false)
		return strings.Contains(b.String(), "marker file")
	}
	for _, windows := range []bool{true, false} {
		engine.CaseBlind = windows
		if claims() == windows {
			t.Errorf("no marker, windows %v: the note claims one: %v", windows, claims())
		}
	}
	if err := os.WriteFile(filepath.Join(local, rclonecmd.MarkerName), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	engine.CaseBlind = true
	if !claims() {
		t.Error("the marker is there and the note does not say so")
	}
}

// A run that stopped for two equal names may have applied ordinary deletes:
// nothing that is said about it claims otherwise.
func TestDuplicateTextsDoNotClaimNothingWasDeleted(t *testing.T) {
	for _, o := range []engine.Outcome{engine.DuplicateNames, engine.PartlyBlocked} {
		if d := describeOutcome(o, "p", 25); strings.Contains(strings.ToLower(d), "deleted") && o == engine.DuplicateNames {
			t.Errorf("%v: %q", o, d)
		} else if strings.Contains(d, "Nothing was deleted") {
			t.Errorf("%v: %q", o, d)
		}
	}
	if d := describeOutcome(engine.DuplicateNames, "p", 25); !strings.Contains(d, "sync or check this folder again") {
		t.Errorf("%q", d)
	}
	for outcome, claims := range map[engine.Outcome]bool{engine.DuplicateNames: false, engine.AccessCheckFailed: true} {
		r, n, _ := newRules()
		r.onStatus("p", syncer.Status{State: syncer.StateAttention, Reason: "folder F needs you",
			Blocked: []engine.BlockedUnit{{Folder: "F", Outcome: outcome}}})
		if len(n.sent) != 1 || strings.Contains(n.sent[0], "nothing was deleted") != claims {
			t.Errorf("%v: %q", outcome, n.sent)
		}
	}
}

func TestDuplicateStopFromSavedStatus(t *testing.T) {
	for _, c := range []struct {
		st   *syncer.Status
		want string
	}{
		{nil, ""},
		{&syncer.Status{Outcome: "DeleteGuard", Reason: "x"}, ""},
		{&syncer.Status{Outcome: "DuplicateNames", Reason: "two items"}, "two items"},
		{&syncer.Status{Outcome: "DuplicateNames", State: syncer.StatePaused, Reason: "two items"}, "two items"},
		{&syncer.Status{Outcome: "DuplicateNames", State: syncer.StateBlocked, Reason: "two items", Recheck: true}, ""},
		{&syncer.Status{Outcome: "DuplicateNames", State: syncer.StateSyncing}, describeOutcome(engine.DuplicateNames, "", 0)},
	} {
		if got := duplicateStop(c.st); got != c.want {
			t.Errorf("%+v: %q, want %q", c.st, got, c.want)
		}
	}
}

// The whole daemon with a Google Drive pair over real rclone and local
// folders: two names that rclone takes for one stop the pair, a confirmation
// is refused, a restart keeps the stop, "Sync now" after a rename clears it.
func TestDaemonStopsAPairWithTwoSameNames(t *testing.T) {
	e := newTestEnv(t)
	e.asDrive(t)
	e.linkFiles(t)
	cloud := filepath.Join(e.remote, "CF")
	e.put(t, cloud, "caf\u00e9.txt", "one")
	e.put(t, cloud, "cafe\u0301.txt", "three")

	stop, sock := e.startDaemon(t)
	defer func() { stop() }()
	cl := &api.Client{SocketPath: sock}
	var p api.Pair
	blocked := func() bool {
		p, _ = cl.Pair("t")
		return p.State == "blocked" && p.Outcome == "DuplicateNames"
	}
	waitCond(t, "the pair to stop", blocked)
	if !strings.Contains(p.Reason, "are in the same Google Drive folder") || len(p.WouldDelete) != 0 {
		t.Fatalf("%+v", p)
	}
	if err := cl.ConfirmDeletes("t"); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("confirm: %v", err)
	}
	stop()

	// A restart: the stop is still there and nothing runs by itself.
	e.put(t, e.local, "new.txt", "new")
	stop, sock = e.startDaemon(t)
	cl = &api.Client{SocketPath: sock}
	waitCond(t, "the stop after a restart", blocked)
	time.Sleep(1500 * time.Millisecond)
	if !blocked() || exists(filepath.Join(cloud, "new.txt")) {
		t.Fatalf("something synced by itself: %+v", p)
	}
	if err := os.Rename(filepath.Join(cloud, "cafe\u0301.txt"), filepath.Join(cloud, "other.txt")); err != nil {
		t.Fatal(err)
	}
	if err := cl.Sync("t"); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "the pair to be idle", func() bool { p, _ = cl.Pair("t"); return p.State == "idle" && p.Outcome == "OK" })
	if !exists(filepath.Join(cloud, "new.txt")) || !exists(filepath.Join(e.local, "other.txt")) {
		t.Fatal("the sync after the rename did not run")
	}
}

func TestOneShotStatusKeepsWhatADuplicateRunReported(t *testing.T) {
	last := time.Now().Add(-time.Hour)
	prev := &syncer.Status{State: syncer.StateIdle, LastSync: last, Conflicts: []string{"old.txt"}}
	st := oneShotStatus(prev, "t", engine.Result{Outcome: engine.DuplicateNames, Message: "two items",
		Conflicts: []string{"c.txt"}, Skipped: []string{"s"}}, nil, 1, time.Now())
	if st.State != syncer.StateBlocked || st.Reason != "two items" || !st.LastSync.Equal(last) ||
		strings.Join(st.Conflicts, ",") != "old.txt,c.txt" || strings.Join(st.Skipped, ",") != "s" || len(prev.Conflicts) != 1 {
		t.Fatalf("%+v", st)
	}
}

// A stop that did not run keeps the skipped files of the last run.
func TestOneShotStatusKeepsSkippedFilesOfAStopThatDidNotRun(t *testing.T) {
	prev := &syncer.Status{State: syncer.StateIdle, Skipped: []string{"a link"}}
	st := oneShotStatus(prev, "t", engine.Result{Outcome: engine.DuplicateNames, Message: "two items", Recheck: true}, nil, 1, time.Now())
	if !st.Recheck || strings.Join(st.Skipped, ",") != "a link" {
		t.Fatalf("%+v", st)
	}
}

// "cloudferry sync" without a daemon prints the conflicts and skipped names of
// a run that stopped for two equal names.
func TestOneShotSyncPrintsWhatADuplicateRunDid(t *testing.T) {
	e := newTestEnv(t)
	e.asDrive(t)
	e.linkFiles(t)
	cloud := filepath.Join(e.remote, "CF")
	e.put(t, cloud, "caf\u00e9.txt", "one")
	e.put(t, cloud, "cafe\u0301.txt", "three")
	e.put(t, e.local, "a.txt", "changed here")
	e.put(t, cloud, "a.txt", "changed in the cloud")
	if err := os.Symlink("b.txt", filepath.Join(e.local, "ln")); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(filepath.Join(e.local, "ln"))
	c := exec.Command("rclone", "--config", e.rc, "lsf", "-R", "-vv", "--format", "ps", e.local)
	c.Env = []string{"PATH=" + os.Getenv("PATH"), "SystemRoot=" + os.Getenv("SystemRoot"), "TEMP=" + os.Getenv("TEMP")}
	lsf, _ := c.CombinedOutput()
	t.Logf("debug: %v %v\n%s", fi.Mode(), err, lsf)
	code, out, errs := e.cf("sync", "t")
	if code != int(syncFailed) || !strings.Contains(errs, "are in the same Google Drive folder") {
		t.Fatalf("code %d\n%s\n%s", code, out, errs)
	}
	// Said once, as CloudFerry's own message.
	if strings.Count(errs, "two items") != 1 || strings.Contains(errs, "rclone said") {
		t.Fatalf("stderr %q", errs)
	}
	if !strings.Contains(out, "conflict (both versions kept): a.txt") || !strings.Contains(out, "skipped: ln") {
		t.Fatalf("stdout %q\nstderr %q", out, errs)
	}
	st, err := readState(e.statePath())
	if err != nil || st.Status == nil || len(st.Status.Conflicts) != 1 || len(st.Status.Skipped) != 1 {
		t.Fatalf("state %+v %v", st.Status, err)
	}
}

// asDrive turns the pair of e into a Google Drive one, which needs CloudFerry's
// own remote. SAFETY: its rclone config is inside the test directory and its
// only remote is an alias of the local "cloud".
func (e *testEnv) asDrive(t *testing.T) {
	t.Helper()
	path, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("rclone is not installed")
	}
	e.rc = filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "cloudferry", "rclone.conf")
	if !strings.HasPrefix(e.rc, e.root) {
		t.Fatalf("SAFETY: the own config is outside the test directory: %s", e.rc)
	}
	writeFile(t, e.rc, "[cf-t.drive]\ntype = alias\nremote = "+e.remote+"\n")
	cmd := exec.Command(path, "--config", e.rc, "listremotes")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + e.home}
	if out, err := cmd.Output(); err != nil || strings.TrimSpace(string(out)) != "cf-t.drive:" {
		t.Fatalf("SAFETY: the own config does not list exactly cf-t.drive: (%q, %v)", out, err)
	}
	cfg := strings.Replace(content(e.cfg), fmt.Sprintf("rclone_config = %q\n", filepath.Join(e.root, "rc.conf")), "", 1)
	cfg = strings.Replace(cfg, "remote = \"testremote\"\n", "", 1)
	writeFile(t, e.cfg, strings.Replace(cfg, `"icloud"`, `"gdrive"`, 1))
}
