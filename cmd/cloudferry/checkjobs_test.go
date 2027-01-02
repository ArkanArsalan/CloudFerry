package main

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// fakeGatedRclone waits in a check while the hold file is there, and fails one
// while the fail file is.
func fakeGatedRclone(f fakeRun) {
	if f.op() == "check" {
		appendFile(f.P["log"], "check "+f.cmd()+"\n")
		if exists(f.P["fail"]) {
			die(7, "rclone: boom, cannot read the cloud")
		}
		if exists(f.P["hold"]) {
			fmt.Println("= zz1\n= zz2")
			fmt.Fprintln(os.Stderr, `{"level":"notice","msg":"stats","stats":{"checks":2,"totalChecks":4}}`)
			for exists(f.P["hold"]) {
				time.Sleep(50 * time.Millisecond)
			}
		}
	}
	f.passOn()
}

// checkGate puts a wrapper in front of the rclone of the test (which is the
// slowRclone wrapper over the real rclone on a temp dir, never a real remote).
// Every "rclone check" is logged ("check <local>"); while the hold file exists
// it prints two combined lines and a stats line (4 files to check) and waits;
// while the fail file exists it fails with a message.
func checkGate(t *testing.T, e *testEnv) (hold, fail, logf string) {
	t.Helper()
	b, err := os.ReadFile(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`rclone_path = (".*")`).FindStringSubmatch(string(b))
	var real string
	if m == nil { // no wrapper yet: the real rclone, with a private config
		if real, err = exec.LookPath("rclone"); err != nil {
			t.Skip("rclone is not installed")
		}
		m = []string{`rclone_path = "x"`}
		b = []byte(strings.Replace(string(b), "[daemon]\n", "[daemon]\n"+m[0]+"\n", 1))
	} else if real, err = strconv.Unquote(m[1]); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	hold, fail, logf = filepath.Join(dir, "hold"), filepath.Join(dir, "fail"), filepath.Join(dir, "log")
	path := fakeProgram(t, dir, "rclone-gate", fakeSpec{Kind: "gate", P: map[string]string{
		"real": real, "log": logf, "hold": hold, "fail": fail}})
	if err := os.WriteFile(e.cfg, []byte(strings.Replace(string(b), m[0], fmt.Sprintf("rclone_path = %q", path), 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	return hold, fail, logf
}

func checkOf(t *testing.T, cl *api.Client, folder string) api.HomeFolderInfo {
	t.Helper()
	f, ok := homeState(t, cl, folder)
	if !ok {
		t.Fatalf("no folder %s", folder)
	}
	return f
}

func waitCheckState(t *testing.T, cl *api.Client, folder, state string) api.HomeFolderInfo {
	t.Helper()
	var f api.HomeFolderInfo
	waitCond(t, folder+" to be "+state, func() bool { f, _ = homeState(t, cl, folder); return f.State == state })
	return f
}

// The check call returns at once, shows live counts, ends "checked" with the
// result and then WAITS: nothing starts until the apply with its token.
func TestCheckRunsInBackgroundCountsAndWaits(t *testing.T) {
	e, cloud := homeModeEnv(t)
	linkHold, linkLog := slowRclone(t, e)
	os.Remove(linkHold)
	hold, _, _ := checkGate(t, e)
	os.WriteFile(hold, nil, 0o600)
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	if _, err := cl.HomeFolderCheck("t", "Documents", ""); err != nil { // returned although rclone is held
		t.Fatal(err)
	}
	var f api.HomeFolderInfo
	waitCond(t, "live counts", func() bool {
		f = checkOf(t, cl, "Documents")
		return f.State == "checking" && f.Check != nil && f.Check.Total == 4 && f.Check.Checked == 2
	})
	if f.Check.Mode != "full" || f.Check.File != "zz2" || f.Check.Result != nil {
		t.Errorf("check info %+v", f.Check)
	}
	os.Remove(hold)
	f = waitCheckState(t, cl, "Documents", "checked")
	r := f.Check.Result
	if r == nil || r.Token == "" || r.DownloadCount != 1 || r.UploadCount != 1 {
		t.Fatalf("result %+v", r)
	}
	time.Sleep(1500 * time.Millisecond)
	if strings.Contains(logText(linkLog), "start") || checkOf(t, cl, "Documents").State != "checked" {
		t.Fatal("something started by itself after the check")
	}
	if exists(filepath.Join(cloud, "Documents", "a.txt")) {
		t.Fatal("the check uploaded a file")
	}
	if note := applyHome(t, cl, "Documents", r.Token); note != "" { // Start
		t.Fatal(note)
	}
	if !exists(filepath.Join(cloud, "Documents", "a.txt")) {
		t.Error("Start did not run the first sync")
	}
}

// One check at a time per pair, but a check runs while another folder's first
// sync runs.
func TestChecksOneAtATimeAndAlongsideALink(t *testing.T) {
	e, _ := homeModeEnv(t)
	linkHold, linkLog := slowRclone(t, e)
	hold, _, checkLog := checkGate(t, e)
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	// a link of Documents is running (held)
	if _, err := cl.HomeFolderCheck("t", "Documents", ""); err != nil {
		t.Fatal(err)
	}
	tok := waitCheckState(t, cl, "Documents", "checked").Check.Result.Token
	if _, err := cl.HomeFolderApply("t", "Documents", tok); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "the link to run", func() bool { return strings.Contains(logText(linkLog), "link=1") })
	// two checks while it runs: the first runs (held), the second waits
	os.WriteFile(hold, nil, 0o600)
	for _, n := range []string{"Pictures", "Other"} {
		if _, err := cl.HomeFolderCheck("t", n, ""); err != nil {
			t.Fatal(err)
		}
	}
	waitCond(t, "a check beside the link", func() bool { return checkOf(t, cl, "Pictures").State == "checking" })
	o := checkOf(t, cl, "Other")
	if o.State != "check_queued" || o.Check == nil || o.Check.QueuePos != 1 || checkOf(t, cl, "Documents").State != "linking" {
		t.Fatalf("Other %+v, Documents %s", o, checkOf(t, cl, "Documents").State)
	}
	started := func() (n int) {
		for _, l := range strings.Split(logText(checkLog), "\n") {
			if strings.Contains(l, filepath.FromSlash("/h/Pictures ")) || strings.Contains(l, filepath.FromSlash("/h/Other ")) {
				n++
			}
		}
		return n
	}
	// "checking" is set before rclone has started: wait for it, then give a
	// second check the chance to start wrongly.
	waitCond(t, "the first check's rclone", func() bool { return started() > 0 })
	time.Sleep(500 * time.Millisecond)
	if started() != 1 {
		t.Fatalf("two checks ran together:\n%s", logText(checkLog))
	}
	os.Remove(hold)
	waitCheckState(t, cl, "Pictures", "checked")
	waitCheckState(t, cl, "Other", "checked")
	os.Remove(linkHold)
}

// Cancel works in check_queued, checking and checked: the folder is off with
// the note, nothing is deleted, the folder the check made is removed again, and
// the token of the finished check is dead.
func TestCancelInEveryCheckState(t *testing.T) {
	e, cloud := homeModeEnv(t)
	hold, _, _ := checkGate(t, e)
	os.WriteFile(hold, nil, 0o600)
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	for _, n := range []string{"Documents", "Pictures"} {
		if _, err := cl.HomeFolderCheck("t", n, ""); err != nil {
			t.Fatal(err)
		}
	}
	waitCheckState(t, cl, "Documents", "checking")
	for _, n := range []string{"Pictures", "Documents"} { // queued, then running
		if _, err := cl.HomeFolderCancel("t", n); err != nil {
			t.Fatal(err)
		}
		if f := waitCheckState(t, cl, n, "off"); !strings.Contains(f.Note, "stopped by you") {
			t.Errorf("%s after cancel: %+v", n, f)
		}
	}
	os.Remove(hold)
	// checked: Trips exists only in the cloud, so its check made ~/Trips
	if _, err := cl.HomeFolderCheck("t", "Trips", ""); err != nil {
		t.Fatal(err)
	}
	tok := waitCheckState(t, cl, "Trips", "checked").Check.Result.Token
	if !exists(filepath.Join(e.home, "Trips")) {
		t.Fatal("the check did not make ~/Trips")
	}
	if _, err := cl.HomeFolderCancel("t", "Trips"); err != nil {
		t.Fatal(err)
	}
	if f := checkOf(t, cl, "Trips"); f.State != "off" || !strings.Contains(f.Note, "stopped by you") {
		t.Errorf("checked then cancelled: %+v", f)
	}
	if exists(filepath.Join(e.home, "Trips")) {
		t.Error("the empty folder of the cancelled check stays")
	}
	if _, err := cl.HomeFolderApply("t", "Trips", tok); err == nil {
		t.Error("the token of a cancelled check was accepted")
	}
	for _, p := range []string{filepath.Join(e.home, "Documents", "a.txt"), filepath.Join(cloud, "Trips", "t.txt")} {
		if !exists(p) {
			t.Errorf("%s was lost", p)
		}
	}
}

// A failed check ends off with rclone's real reason; the journal has a WARN.
func TestFailedCheckIsOffWithTheRealReason(t *testing.T) {
	e, _ := homeModeEnv(t)
	_, fail, _ := checkGate(t, e)
	os.WriteFile(fail, nil, 0o600)
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	if _, err := cl.HomeFolderCheck("t", "Documents", ""); err != nil {
		t.Fatal(err)
	}
	f := waitCheckState(t, cl, "Documents", "off")
	if !strings.Contains(f.Note, "boom, cannot read the cloud") || f.Reason != "" {
		t.Errorf("note %q reason %q", f.Note, f.Reason)
	}
	waitCond(t, "the journal WARN", func() bool { return strings.Contains(e.logs.String(), "check failed") })
	os.Remove(fail) // and a retry works
	if _, err := cl.HomeFolderCheck("t", "Documents", ""); err != nil {
		t.Fatal(err)
	}
	waitCheckState(t, cl, "Documents", "checked")
}

// Quick check: offered only for a folder on both sides that is big enough;
// refused otherwise; it compares size and date and says so.
func TestQuickCheckOfferedRefusedAndResult(t *testing.T) {
	old := quickMinBytes
	quickMinBytes = 5
	defer func() { quickMinBytes = old }()
	e, _ := homeModeEnv(t)
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	waitCond(t, "the size count", func() bool { return checkOf(t, cl, "Documents").QuickOffered })
	if checkOf(t, cl, "Pictures").QuickOffered || checkOf(t, cl, "Trips").QuickOffered {
		t.Error("quick offered for a folder that is on one side only")
	}
	for _, n := range []string{"Pictures", "Trips"} {
		if _, err := cl.HomeFolderCheck("t", n, "quick"); err == nil {
			t.Errorf("quick check of %s accepted", n)
		}
	}
	if _, err := cl.HomeFilesCheck("t", "quick"); err == nil {
		t.Error("quick check of the home files accepted")
	}
	if _, err := cl.HomeFolderCheck("t", "Documents", "sloppy"); err == nil {
		t.Error("an unknown mode was accepted")
	}
	if _, err := cl.HomeFolderCheck("t", "Documents", "quick"); err != nil {
		t.Fatal(err)
	}
	f := waitCheckState(t, cl, "Documents", "checked")
	r := f.Check.Result
	if f.Check.Mode != "quick" || !r.SizeOnly || r.UploadCount != 1 || r.DownloadCount != 1 || r.Token == "" {
		t.Fatalf("quick result %+v / %+v", f.Check, r)
	}
	if note := applyHome(t, cl, "Documents", r.Token); note != "" {
		t.Fatal(note)
	}
}

// A difference the quick check misses (same size, date within a second, other
// content) is not lost: the first sync keeps the cloud version and the
// overwritten local copy goes to the trash (D-025).
func TestQuickMissedDifferenceGoesToTrash(t *testing.T) {
	old := quickMinBytes
	quickMinBytes = 1
	defer func() { quickMinBytes = old }()
	e, cloud := homeModeEnv(t)
	lp, cp := filepath.Join(e.home, "Documents", "same.txt"), filepath.Join(cloud, "Documents", "same.txt")
	os.WriteFile(lp, []byte("LOCAL-AAAA"), 0o644)
	os.WriteFile(cp, []byte("CLOUD-BBBB"), 0o644)
	now := time.Now().Add(-time.Hour)
	os.Chtimes(lp, now, now)
	os.Chtimes(cp, now, now.Add(500*time.Millisecond))
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	waitCond(t, "quick offered", func() bool { return checkOf(t, cl, "Documents").QuickOffered })
	if _, err := cl.HomeFolderCheck("t", "Documents", "quick"); err != nil {
		t.Fatal(err)
	}
	r := waitCheckState(t, cl, "Documents", "checked").Check.Result
	if r.RenameCount != 0 {
		t.Fatalf("the quick check saw the difference after all: %+v", r)
	}
	if note := applyHome(t, cl, "Documents", r.Token); note != "" {
		t.Fatal(note)
	}
	if b, _ := os.ReadFile(lp); string(b) != "CLOUD-BBBB" {
		t.Fatalf("local file is %q; the test setup does not trigger an overwrite", b)
	}
	var inTrash string
	_ = filepath.WalkDir(e.root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() && !strings.HasPrefix(p, e.home) && !strings.HasPrefix(p, e.remote) {
			if b, _ := os.ReadFile(p); string(b) == "LOCAL-AAAA" {
				inTrash = p
			}
		}
		return nil
	})
	if inTrash == "" || !strings.Contains(inTrash, "trash") {
		t.Errorf("the overwritten local copy is not in the trash (found %q)", inTrash)
	}
}

// The results are in memory only: after a restart the folder is off with
// "check again" and nothing starts by itself.
func TestRestartDropsChecks(t *testing.T) {
	e, _ := homeModeEnv(t)
	_, linkLog := slowRclone(t, e)
	stop, sock := e.startDaemon(t)
	cl := &api.Client{SocketPath: sock}
	if _, err := cl.HomeFolderCheck("t", "Documents", ""); err != nil {
		t.Fatal(err)
	}
	waitCheckState(t, cl, "Documents", "checked")
	if code := stop(); code != 0 {
		t.Fatalf("exit %d", code)
	}
	stop2, sock2 := e.startDaemon(t)
	defer stop2()
	cl = &api.Client{SocketPath: sock2}
	time.Sleep(1500 * time.Millisecond)
	if f := checkOf(t, cl, "Documents"); f.State != "off" || f.Note != "check again" || f.Check != nil {
		t.Errorf("after restart: %+v", f)
	}
	if strings.Contains(logText(linkLog), "start") {
		t.Error("something started by itself")
	}
}

// Only the three events notify, in plain words.
func TestStepNotificationsAreThreeAndPlain(t *testing.T) {
	r, f, _ := newRules()
	r.onCheckDone("p", "Documents", "")
	r.onFirstSyncDone("p", "Documents")
	r.onStopped("p", "Documents", "rclonecmd: check failed (exit 7): rclone said no\nsecond line")
	var nilRules *notifyRules
	nilRules.onCheckDone("p", "x", "") // switched off: no panic
	want := []string{"Documents checked: review and press Start.", "Documents is synced.", "Documents stopped: check failed (exit 7): the sync tool said no second line. Nothing was deleted."}
	if f.count() != 3 {
		t.Fatalf("sent %v", f.sent)
	}
	for i, w := range want {
		if !strings.HasSuffix(f.sent[i], "| "+w) {
			t.Errorf("notification %d = %q, want ...%q", i, f.sent[i], w)
		}
		if l := strings.ToLower(f.sent[i]); strings.Contains(l, "rclone") || strings.Contains(l, "bisync") {
			t.Errorf("internal word in %q", f.sent[i])
		}
	}
}

// While a folder is checked or being set up it can only be cancelled: on again,
// off and a new preview are refused, sign-in waits for a running check, and the
// other folders and Sync now keep working.
func TestLocksWhileCheckingOrChecked(t *testing.T) {
	e, _ := homeModeEnv(t)
	hold, _, _ := checkGate(t, e)
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	if _, err := cl.HomeFolderCheck("t", "Documents", ""); err != nil {
		t.Fatal(err)
	}
	waitCheckState(t, cl, "Documents", "checked")
	if _, err := cl.HomeFolderCheck("t", "Documents", ""); err == nil {
		t.Error("a second check of a checked folder was accepted")
	}
	if _, err := cl.HomeFolderPreview("t", "Documents"); err == nil {
		t.Error("a preview of a checked folder was accepted")
	}
	if _, err := cl.HomeFolderOff("t", "Documents"); err == nil || !strings.Contains(err.Error(), "wait until Documents is done or cancel it") {
		t.Errorf("off of a checked folder: %v", err)
	}
	os.WriteFile(hold, nil, 0o600)
	if _, err := cl.HomeFolderCheck("t", "Pictures", ""); err != nil { // another folder is fine
		t.Fatal(err)
	}
	waitCheckState(t, cl, "Pictures", "checking")
	if _, err := cl.HomeFolderApply("t", "Pictures", "x"); err == nil {
		t.Error("Start of a folder that is still being checked was accepted")
	}
	_, err := cl.LoginStart("t", api.LoginStartRequest{AppleID: "a@b.c", Password: "pw"})
	if err == nil || !strings.Contains(err.Error(), "wait until Pictures is done or cancel it") {
		t.Errorf("sign-in during a check: %v", err)
	}
	if err := cl.Sync("t"); err != nil {
		t.Errorf("Sync now refused: %v", err)
	}
	os.Remove(hold)
}
