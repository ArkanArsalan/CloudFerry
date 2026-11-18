package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// SAFETY: fake HOME and local-directory "cloud" of homeModeEnv only.

// QA gap (D-054 + D-052): while a rename is unresolved (both folders exist, the
// pair is paused with a note) a clean check must not start the first sync.
func TestQAUnresolvedRenameNeverAutoStartsAFirstSync(t *testing.T) {
	e, cloud := homeModeEnv(t)
	setAutoStart(t, e, true)
	os.MkdirAll(filepath.Join(e.remote, "CF2"), 0o755)
	setIntent(t, e, "CF", "CF2")
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	if p, err := cl.Pair("t"); err != nil || p.CloudFolderNote == "" {
		t.Fatalf("expected an unresolved rename: %+v %v", p, err)
	}
	_, _ = cl.HomeFolderCheck("t", "Documents", "") // refusing is fine too
	time.Sleep(3 * time.Second)
	if exists(filepath.Join(cloud, "Documents", "a.txt")) || exists(filepath.Join(e.home, "Documents", "c.txt")) {
		t.Fatal("a first sync ran while a rename was unresolved")
	}
}

// QA gap (D-054 + D-052): after a switch to an existing folder where a file
// differs on both sides, the re-check is not clean, so it waits for Start.
func TestQASwitchRecheckWithReplaceWaitsForStart(t *testing.T) {
	e, cloud := homeModeEnv(t)
	cl, stop := linkedDocs(t, e)
	defer stop()
	setAutoStart(t, e, true) // the daemon reads it on each check
	other := filepath.Join(e.remote, "Other2", "Documents")
	os.MkdirAll(other, 0o755)
	e.put(t, other, "a.txt", "different cloud version")
	old := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(other, "a.txt"), old, old)
	if _, err := cl.CloudFolderSwitch("t", "Other2"); err != nil {
		t.Fatal(err)
	}
	f := waitChecked(t, cl)
	if f.Check.Result.ReplacedCount+f.Check.Result.RenameCount == 0 {
		t.Fatalf("expected a replaced or kept-twice file: %+v", f.Check.Result)
	}
	time.Sleep(1500 * time.Millisecond)
	if st := checkOf(t, cl, "Documents").State; st != "checked" {
		t.Fatalf("a not-clean re-check moved on to %s by itself", st)
	}
	if b, _ := os.ReadFile(filepath.Join(other, "a.txt")); string(b) != "different cloud version" {
		t.Error("the cloud file changed without Start")
	}
	if !exists(filepath.Join(cloud, "Documents", "c.txt")) {
		t.Error("old cloud folder touched")
	}
}

// A check asked for while a rename or switch is in progress is refused.
func TestCheckRefusedWhileCloudFolderChanges(t *testing.T) {
	d := &pairDaemon{}
	d.changingCloud.Store(true)
	if err := d.cloudChangeErr(); err == nil {
		t.Fatal("a check during a rename was not refused")
	}
	d.changingCloud.Store(false)
	d.pmu.Lock()
	d.pair.RemotePath = "X"
	d.pmu.Unlock()
	if d.pairSnap().RemotePath != "X" {
		t.Fatal("pairSnap does not see the new path")
	}
}
