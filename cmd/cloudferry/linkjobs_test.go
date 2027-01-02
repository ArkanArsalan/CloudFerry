package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// fakeSlowRclone logs each bisync with its start and end. The first link waits
// while the hold file is there, and says so when it is asked to stop.
func fakeSlowRclone(f fakeRun) {
	if f.arg(1) != "bisync" {
		f.passOn()
		return
	}
	stop := make(chan os.Signal, 1)
	link := 0
	if strings.Contains(" "+f.cmd()+" ", " --resync ") {
		link = 1
		// Before "start" is logged: a test stops the daemon as soon as it sees it.
		signal.Notify(stop, stopSignal())
	}
	stopped := func() {
		appendFile(f.P["log"], "term "+f.arg(2)+"\n")
		os.Exit(143)
	}
	appendFile(f.P["log"], fmt.Sprintf("start %s link=%d\n", f.arg(2), link))
	if link == 1 {
		fmt.Fprintln(os.Stderr, `{"level":"info","msg":"stats","stats":{"bytes":50,"totalBytes":100,"transfers":1,"totalTransfers":2,"transferring":[{"name":"a.txt"}]}}`)
		for exists(f.P["hold"]) {
			select {
			case <-stop:
				stopped()
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	code := f.child()
	select {
	case <-stop:
		stopped()
	default:
	}
	appendFile(f.P["log"], "end "+f.arg(2)+"\n")
	os.Exit(code)
}

// slowRclone puts a wrapper in front of the real rclone (never a real remote:
// homeModeEnv uses a private alias remote on a temp dir). Every bisync is
// logged ("start <local> link=0|1", "end <local>", "term <local>"). The first
// link (--resync) prints one stats line, then waits while the hold file
// exists; SIGTERM ends it.
func slowRclone(t *testing.T, e *testEnv) (hold, logf string) {
	t.Helper()
	real, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("rclone is not installed")
	}
	dir := t.TempDir()
	hold, logf = filepath.Join(dir, "hold"), filepath.Join(dir, "log")
	path := fakeProgram(t, dir, "rclone-wrapper", fakeSpec{Kind: "slow", P: map[string]string{"real": real, "log": logf, "hold": hold}})
	b, err := os.ReadFile(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.cfg, []byte(strings.Replace(string(b), "[daemon]\n", fmt.Sprintf("[daemon]\nrclone_path = %q\n", path), 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return hold, logf
}

func logLines(logf string) []string {
	b, _ := os.ReadFile(logf)
	return strings.Fields(strings.ReplaceAll(strings.TrimSpace(string(b)), "\n", " \n "))
}

func logText(logf string) string { b, _ := os.ReadFile(logf); return string(b) }

func homeState(t *testing.T, cl *api.Client, folder string) (api.HomeFolderInfo, bool) {
	t.Helper()
	l, err := cl.HomeFolders("t")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range l.Folders {
		if f.Name == folder {
			return f, true
		}
	}
	return api.HomeFolderInfo{}, false
}

func previewApply(t *testing.T, cl *api.Client, folder string) {
	t.Helper()
	pv, err := cl.HomeFolderPreview("t", folder)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.HomeFolderApply("t", folder, pv.Token); err != nil {
		t.Fatal(err)
	}
}

// The apply returns while the link runs; state, progress and the pair text
// show it live; progress events carry folder and phase; the end is "on".
func TestLinkJobRunsInBackgroundWithProgress(t *testing.T) {
	e, cloud := homeModeEnv(t)
	hold, logf := slowRclone(t, e)
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	evs, err := cl.Events(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	previewApply(t, cl, "Documents") // returned although rclone is held
	waitCond(t, "the link to start", func() bool { return strings.Contains(logText(logf), "link=1") })
	var f api.HomeFolderInfo
	waitCond(t, "linking with progress", func() bool {
		f, _ = homeState(t, cl, "Documents")
		return f.State == "linking" && f.Progress != nil
	})
	if f.Progress.Phase != "link" || f.Progress.Folder != "Documents" || f.Progress.TotalBytes != 100 || f.Progress.File != "a.txt" {
		t.Errorf("progress %+v", f.Progress)
	}
	if p, _ := cl.Pair("t"); !strings.Contains(p.Reason, "Setting up Documents (first sync); other changes wait") {
		t.Errorf("pair says %q / %q", p.State, p.Reason)
	}
	var sawProgress bool
	deadline := time.After(5 * time.Second)
	for !sawProgress {
		select {
		case ev := <-evs:
			var pd api.ProgressData
			if ev.Kind == "progress" && json.Unmarshal(ev.Data, &pd) == nil && pd.Phase == "link" && pd.Folder == "Documents" && pd.TotalBytes == 100 {
				sawProgress = true
			}
		case <-deadline:
			t.Fatal("no progress event with folder and phase")
		}
	}
	os.Remove(hold)
	if st, note := waitLinkEnd(t, cl, "Documents"); st != "on" {
		t.Fatalf("state %s note %q", st, note)
	}
	if !exists(filepath.Join(cloud, "Documents", "a.txt")) {
		t.Error("the link did not copy the files")
	}
}

// Two applies run one after another; neither overlaps the other or a normal
// sync (a sync asked for meanwhile waits for the link).
func TestLinkJobsNeverOverlap(t *testing.T) {
	e, _ := homeModeEnv(t)
	hold, logf := slowRclone(t, e)
	os.Remove(hold) // Documents links at once, so a normal sync has a unit to run
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	if note := applyHome(t, cl, "Documents", mustToken(t, cl, "Documents")); note != "" {
		t.Fatal(note)
	}
	os.WriteFile(hold, nil, 0o600)
	// Preview Other before Pictures starts: a preview waits while another
	// folder's first sync runs (I5), and Pictures' is held open (hung under -race).
	pv, err := cl.HomeFolderPreview("t", "Other")
	if err != nil {
		t.Fatal(err)
	}
	previewApply(t, cl, "Pictures")
	if _, err := cl.HomeFolderApply("t", "Other", pv.Token); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "Pictures linking", func() bool { f, _ := homeState(t, cl, "Pictures"); return f.State == "linking" })
	if f, _ := homeState(t, cl, "Other"); f.State != "queued" {
		t.Errorf("second folder is %q, want queued", f.State)
	}
	if _, err := cl.HomeFolderApply("t", "Other", pv.Token); err == nil {
		t.Error("the same folder was queued twice")
	}
	if err := cl.Sync("t"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	if ls := strings.Split(strings.TrimSpace(logText(logf)), "\n"); !strings.HasSuffix(ls[len(ls)-1], "Pictures link=1") || strings.Contains(logText(logf), "Other") {
		t.Fatalf("a sync or the second link started while the first link runs:\n%s", logText(logf)) // the last line must be the running link
	}
	os.Remove(hold)
	for _, f := range []string{"Pictures", "Other"} {
		if st, note := waitLinkEnd(t, cl, f); st != "on" {
			t.Fatalf("%s: %s %s", f, st, note)
		}
	}
	waitCond(t, "a normal sync after the links", func() bool { return strings.Contains(logText(logf), "link=0") })
	// every bisync ended before the next one started
	open := 0
	for _, l := range strings.Split(strings.TrimSpace(logText(logf)), "\n") {
		switch {
		case strings.HasPrefix(l, "start"):
			open++
		case strings.HasPrefix(l, "end"), strings.HasPrefix(l, "term"):
			open--
		}
		if open > 1 {
			t.Fatalf("two rclone bisync runs overlapped:\n%s", logText(logf))
		}
	}
}

func mustToken(t *testing.T, cl *api.Client, folder string) string {
	t.Helper()
	pv, err := cl.HomeFolderPreview("t", folder)
	if err != nil {
		t.Fatal(err)
	}
	return pv.Token
}

// Cancel stops a running link (SIGTERM) and drops a queued one. Nothing is
// deleted, both folders end off with the note, and a retry works.
func TestLinkJobCancelRunningAndQueued(t *testing.T) {
	e, cloud := homeModeEnv(t)
	hold, logf := slowRclone(t, e)
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	// Both previews before either Start: a preview waits while another folder's
	// first sync runs (I5), and that sync is held open here (hung under -race).
	pvD, err := cl.HomeFolderPreview("t", "Documents")
	if err != nil {
		t.Fatal(err)
	}
	pvP, err := cl.HomeFolderPreview("t", "Pictures")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.HomeFolderApply("t", "Documents", pvD.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.HomeFolderApply("t", "Pictures", pvP.Token); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "Documents' rclone to run", func() bool { return strings.Contains(logText(logf), "link=1") })
	if _, err := cl.HomeFolderCancel("t", "Pictures"); err != nil { // queued: dropped
		t.Fatal(err)
	}
	if f, _ := homeState(t, cl, "Pictures"); f.State != "off" || !strings.Contains(f.Note, "stopped by you; nothing was deleted") {
		t.Errorf("queued job after cancel: %+v", f)
	}
	if _, err := cl.HomeFolderCancel("t", "Documents"); err != nil { // running: rclone gets SIGTERM
		t.Fatal(err)
	}
	st, note := waitLinkEnd(t, cl, "Documents")
	if st != "off" || note != stoppedByUser {
		t.Fatalf("running job after cancel: %s %q", st, note)
	}
	if f, _ := homeState(t, cl, "Documents"); f.Reason != "" {
		t.Errorf("a hard reason after cancel: %q (the toggle must stay usable)", f.Reason)
	}
	if !strings.Contains(logText(logf), "term ") || strings.Count(logText(logf), "start") != 1 {
		t.Errorf("rclone log:\n%s", logText(logf))
	}
	if _, err := cl.HomeFolderCancel("t", "Documents"); err == nil {
		t.Error("cancel of a folder that is not being set up accepted")
	}
	for _, p := range []string{filepath.Join(e.home, "Documents", "a.txt"), filepath.Join(e.home, "Pictures", "p.jpg"), filepath.Join(cloud, "Documents", "c.txt")} {
		if !exists(p) {
			t.Errorf("%s was lost", p)
		}
	}
	os.Remove(hold)
	if note := applyHome(t, cl, "Documents", mustToken(t, cl, "Documents")); note != "" {
		t.Fatalf("retry: %s", note)
	}
}

// Stopping the daemon during a link stops rclone, the folder is off after the
// restart and nothing resumes by itself.
func TestLinkJobShutdownStopsLink(t *testing.T) {
	e, cloud := homeModeEnv(t)
	_, logf := slowRclone(t, e)
	stop, sock := e.startDaemon(t)
	cl := &api.Client{SocketPath: sock}
	previewApply(t, cl, "Documents")
	waitCond(t, "the link to start", func() bool { return strings.Contains(logText(logf), "link=1") })
	if code := stop(); code != 0 {
		t.Fatalf("daemon exit code %d", code)
	}
	if !strings.Contains(logText(logf), "term ") {
		t.Errorf("rclone was not stopped:\n%s", logText(logf))
	}
	if !strings.Contains(e.logs.String(), "") || exists(filepath.Join(cloud, "Documents", "a.txt")) {
		t.Error("the link left files behind in the cloud")
	}
	stop2, sock2 := e.startDaemon(t)
	defer stop2()
	cl = &api.Client{SocketPath: sock2}
	time.Sleep(1500 * time.Millisecond)
	if f, _ := homeState(t, cl, "Documents"); f.State != "off" {
		t.Errorf("after restart Documents is %q", f.State)
	}
	if n := strings.Count(logText(logf), "start"); n != 1 {
		t.Errorf("something resumed by itself:\n%s", logText(logf))
	}
	if !exists(filepath.Join(e.home, "Documents", "a.txt")) {
		t.Error("local file lost")
	}
}

// The queue itself: FIFO, one job per folder, the token must be the one of the
// last preview, a queued job is dropped by stop and leaves the note.
func TestLinkQueueRules(t *testing.T) {
	var q linkQueue
	mk := func(key, tok string) *linkJob {
		ctx, cancel := context.WithCancel(context.Background())
		return &linkJob{key: key, token: tok, ctx: ctx, cancel: cancel}
	}
	q.rememberToken("A", "ta")
	q.rememberToken("B", "tb")
	if _, err := q.add(mk("A", "wrong")); err == nil {
		t.Fatal("a token that is not the last preview's was accepted")
	}
	a, b := mk("A", "ta"), mk("B", "tb")
	if start, err := q.add(a); err != nil || !start {
		t.Fatalf("first add: %v %v", start, err)
	}
	if start, err := q.add(b); err != nil || start {
		t.Fatalf("second add must not start a second worker: %v %v", start, err)
	}
	if _, err := q.add(mk("A", "ta")); err == nil {
		t.Fatal("the same folder was queued twice")
	}
	if j := q.next(); j != a || !a.taken {
		t.Fatal("the queue is not first in first out")
	}
	if !q.stop("B") || b.ctx.Err() == nil {
		t.Fatal("a queued job was not dropped")
	}
	if v := q.snapshot()["B"]; v.note != stoppedByUser || v.state != "" {
		t.Errorf("view %+v", v)
	}
	if !q.stop("A") || a.ctx.Err() == nil || !q.wasCanceled(a) {
		t.Fatal("the running job was not stopped")
	}
	if q.stop("C") {
		t.Fatal("stop of an unknown folder reported a job")
	}
	q.finish(a, stoppedByUser)
	if q.next() != nil || q.summary() != "" {
		t.Fatal("the queue is not empty after both jobs ended")
	}
}
