package e2e

// Targeted fault-injection tests (T-0.2.8). Real rclone, local directories as
// the "cloud", the isolated environment of env(). The test binary stands in
// for rclone (daemon.rclone_path): it logs every bisync call and, depending on
// the content of a control file, slows the real rclone down or fakes a failure.
// Every kill targets the exact PID of a process this test started.

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ArkanArsalan/CloudFerry/internal/testutil"
)

// useWrapper points the pair's config at the wrapper rclone. Control file
// <root>/ctl/mode holds "slow", "kill", or "exit N" (stderr text from
// <root>/ctl/stderr); empty or missing means: run the real rclone.
func (e *testEnv) useWrapper() {
	e.t.Helper()
	ctl := filepath.Join(e.root, "ctl")
	if err := os.MkdirAll(ctl, 0o700); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ctl, "real"), []byte(rclonePath), 0o600); err != nil {
		e.t.Fatal(err)
	}
	wrapper := testutil.SelfAs(e.t, ctl, "rclone")
	b, err := os.ReadFile(e.cfg)
	if err != nil {
		e.t.Fatal(err)
	}
	nb := strings.Replace(string(b), "[daemon]\n", fmt.Sprintf("[daemon]\nrclone_path = %q\n", wrapper), 1)
	if nb == string(b) {
		e.t.Fatal("config has no [daemon] section")
	}
	if err := os.WriteFile(e.cfg, []byte(nb), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

// rcloneWrapper is what useWrapper puts in place of rclone. It takes its
// control files from its own folder, because the daemon passes rclone only a
// small environment.
func rcloneWrapper() {
	ctl := filepath.Dir(os.Args[0])
	real, err := os.ReadFile(filepath.Join(ctl, "real"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "wrapper:", err)
		os.Exit(99)
	}
	args := os.Args[1:]
	if !slices.Contains(args, "bisync") {
		execReal(string(real), args)
	}
	f, err := os.OpenFile(filepath.Join(ctl, "calls.log"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		os.Exit(99)
	}
	fmt.Fprintln(f, strings.Join(args, " "))
	f.Close()
	b, _ := os.ReadFile(filepath.Join(ctl, "mode"))
	switch mode := append(strings.Fields(string(b)), "", ""); mode[0] {
	case "slow":
		args = append(args, "--bwlimit", "60k")
	case "kill":
		killSelf()
	case "exit":
		text, _ := os.ReadFile(filepath.Join(ctl, "stderr"))
		os.Stderr.Write(text)
		code, err := strconv.Atoi(mode[1])
		if err != nil {
			os.Exit(99)
		}
		os.Exit(code)
	}
	execReal(string(real), args)
}

func (e *testEnv) setMode(mode, stderr string) {
	e.t.Helper()
	ctl := filepath.Join(e.root, "ctl")
	if err := os.WriteFile(filepath.Join(ctl, "mode"), []byte(mode+"\n"), 0o600); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ctl, "stderr"), []byte(stderr+"\n"), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

// calls returns the logged bisync invocations.
func (e *testEnv) calls() []string {
	b, _ := os.ReadFile(filepath.Join(e.root, "ctl", "calls.log"))
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

// resyncs counts bisync invocations that carry --resync (a first link or re-link).
func (e *testEnv) resyncs() int {
	n := 0
	for _, c := range e.calls() {
		if strings.Contains(c, "--resync") {
			n++
		}
	}
	return n
}

// trashFiles counts files in the local trash: every sync-made local deletion or
// overwrite lands there (I3), so a non-destructive scenario leaves it empty.
func (e *testEnv) trashFiles() int {
	n := 0
	filepath.Walk(filepath.Join(e.dataHome, "cloudferry", "trash"), func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.Name() != "index.json" && !strings.HasSuffix(info.Name(), ".json") {
			n++
		}
		return nil
	})
	return n
}

// trashHolds reports whether a file in the trash has this content.
func (e *testEnv) trashHolds(content string) bool {
	found := false
	filepath.Walk(filepath.Join(e.dataHome, "cloudferry", "trash"), func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			b, _ := os.ReadFile(p)
			found = found || string(b) == content
		}
		return nil
	})
	return found
}

// daemon is a "cloudferry run" this test started; kill and stop use its exact PID.
type daemon struct {
	e    *testEnv
	cmd  *exec.Cmd
	done chan error
	out  bytes.Buffer
}

func (e *testEnv) startDaemon() *daemon {
	e.t.Helper()
	d := &daemon{e: e, done: make(chan error, 1)}
	d.cmd = e.command("run")
	d.cmd.SysProcAttr = daemonAttr()
	d.cmd.Stdout, d.cmd.Stderr = &d.out, &d.out
	if err := d.cmd.Start(); err != nil {
		e.t.Fatal(err)
	}
	go func() { d.done <- d.cmd.Wait() }()
	e.t.Cleanup(func() {
		if d.cmd.ProcessState == nil {
			select {
			case <-d.done:
			default:
				_ = d.cmd.Process.Kill()
				<-d.done
			}
		}
	})
	waitFor(e.t, 15*time.Second, "daemon to start", func() bool {
		out, _, _ := e.cf("status", "t")
		return strings.Contains(out, fmt.Sprintf("daemon running (PID %d)", d.cmd.Process.Pid))
	})
	return d
}

// kill ends the daemon at once, as a crash does: it cannot react.
func (d *daemon) kill() {
	d.e.t.Helper()
	_ = d.cmd.Process.Kill()
	select {
	case <-d.done:
	case <-time.After(10 * time.Second):
		d.e.t.Fatal("daemon did not die after being killed")
	}
}

func (d *daemon) stop() {
	d.e.t.Helper()
	if err := stopDaemon(d.cmd.Process); err != nil {
		d.e.t.Errorf("cannot ask the daemon to stop: %v", err)
	}
	select {
	case err := <-d.done:
		if err != nil {
			d.e.t.Errorf("daemon did not exit 0: %v\n%s", err, d.out.String())
		}
	case <-time.After(30 * time.Second):
		_ = d.cmd.Process.Kill()
		<-d.done
		d.e.t.Errorf("daemon did not stop within 30s\n%s", d.out.String())
	}
}

// foldersEnable runs "cloudferry folders enable --yes t" (a two-level command:
// --config goes after the sub-command, so e.command cannot be used).
func foldersEnable(t *testing.T, e *testEnv) {
	t.Helper()
	cmd := exec.Command(binPath, "folders", "enable", "--config", e.cfg, "--yes", "t")
	cmd.Env, cmd.Dir = e.environ, e.root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("folders enable: %v\n%s", err, out)
	}
}

func bulk(n int) string { return strings.Repeat("x", n) }

// convergedTo waits until both sides hold exactly want.
func (e *testEnv) convergedTo(d time.Duration, want map[string]string) {
	e.t.Helper()
	deadline := time.Now().Add(d)
	var l, r map[string]string
	for {
		l, r = files(e.t, e.local), files(e.t, e.cloud)
		if mapsEqual(l, want) && mapsEqual(r, want) {
			return
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("sides did not converge to %d files.\nlocal: %v\ncloud: %v", len(want), keys(l), keys(r))
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

func keys(m map[string]string) []string {
	var k []string
	for n := range m {
		k = append(k, n)
	}
	return k
}

// waitSlowBisync waits until a (slow) non-resync bisync has been started after
// call number `after`, and lets its transfers begin.
func (e *testEnv) waitSlowBisync(after int) {
	e.t.Helper()
	waitFor(e.t, 30*time.Second, "a bisync run to start", func() bool { return len(e.calls()) > after })
	time.Sleep(1200 * time.Millisecond)
}

// SCENARIO 1 (I1, I6, FR-3, FR-11): kill the daemon while a sync with several
// transfers (both directions) is running. On Linux the rclone child gets SIGTERM
// from the kernel (Pdeathsig, FX-1), so it releases its lock; on Windows the job
// object ends it with the daemon, and its lock is found stale. Either way the
// restarted daemon must converge without waiting out a lock.
func TestFaultKillDaemonMidSync(t *testing.T) {
	e := env(t)
	e.useWrapper()
	put(t, e.local, "base.txt", "base")
	e.link()
	linkResyncs := e.resyncs()
	d := e.startDaemon()
	// let the startup sync finish before slowing down
	waitFor(t, 20*time.Second, "startup sync", func() bool { return len(e.calls()) > linkResyncs })
	time.Sleep(1500 * time.Millisecond)

	e.setMode("slow", "")
	want := map[string]string{"base.txt": "base"}
	n := len(e.calls())
	for i := 0; i < 3; i++ {
		l, c := fmt.Sprintf("local%d.bin", i), fmt.Sprintf("cloud%d.bin", i)
		put(t, e.local, l, bulk(50_000)+l)
		put(t, e.cloud, c, bulk(50_000)+c)
		want[l], want[c] = bulk(50_000)+l, bulk(50_000)+c
	}
	// local changes are journaled by the watcher; the cloud ones are found by the sync we ask for
	mustCF(t, e, "sync", "t")
	e.waitSlowBisync(n)
	if len(files(t, e.cloud)) == len(want) && len(files(t, e.local)) == len(want) {
		t.Fatal("precondition: the sync already finished, so the kill would not be mid-sync")
	}
	d.kill()

	put(t, e.local, "while-down.txt", "made while the daemon was dead")
	want["while-down.txt"] = "made while the daemon was dead"
	e.setMode("", "")
	d2 := e.startDaemon()
	e.convergedTo(90*time.Second, want) // exactly the expected set: nothing lost, no copies, no duplicates
	d2.stop()
	if got := e.resyncs(); got != linkResyncs {
		t.Errorf("a resync ran after the kill: %d resync calls, only the link's %d expected\n%v", got, linkResyncs, e.calls())
	}
	if n := e.trashFiles(); n != 0 {
		t.Errorf("%d file(s) in the local trash; nothing should have been deleted", n)
	}
}

// SCENARIO 2 (FR-3): a torn journal tail. Entries made before a kill stay in the
// journal (the sync that would clear them never finished). Format rules (journal
// doc): an unterminated last line is discarded as torn; a newline-terminated bad
// line is damage and becomes an overflow entry. Either way the startup sync is a
// full bisync, so nothing is lost. Both variants run here.
func TestFaultTornJournalTail(t *testing.T) {
	for _, variant := range []string{"truncated", "corrupt-terminated"} {
		t.Run(variant, func(t *testing.T) {
			e := env(t)
			e.useWrapper()
			put(t, e.local, "base.txt", "base")
			e.link()
			linkResyncs := e.resyncs()
			d := e.startDaemon()
			waitFor(t, 20*time.Second, "startup sync", func() bool { return len(e.calls()) > linkResyncs })
			time.Sleep(1500 * time.Millisecond)

			e.setMode("kill", "") // every sync dies: the journal entries are never acknowledged
			n := len(e.calls())
			want := map[string]string{"base.txt": "base"}
			for i := 0; i < 3; i++ {
				name := fmt.Sprintf("j%d.txt", i)
				put(t, e.local, name, "journaled "+name)
				want[name] = "journaled " + name
			}
			waitFor(t, 30*time.Second, "a doomed sync", func() bool { return len(e.calls()) > n })
			d.kill()

			js, _ := filepath.Glob(filepath.Join(e.root, "xs", "*", "journal", "t.jsonl"))
			if len(js) != 1 {
				t.Fatalf("journal file not found: %v", js)
			}
			b, err := os.ReadFile(js[0])
			if err != nil || !bytes.Contains(b, []byte("j2.txt")) {
				t.Fatalf("journal does not hold the unsynced entries (%v):\n%s", err, b)
			}
			var nb []byte
			switch variant {
			case "truncated": // cut the last line in the middle: no newline, bad CRC
				nb = b[:len(b)-12]
			default: // garbage line terminated by a newline, after the good ones
				nb = append(append([]byte{}, b...), []byte("deadbeef {\"s\":99,garbage\n")...)
			}
			if err := os.WriteFile(js[0], nb, 0o600); err != nil {
				t.Fatal(err)
			}

			e.setMode("", "")
			d2 := e.startDaemon()
			e.convergedTo(60*time.Second, want)
			d2.stop()
			if got := e.resyncs(); got != linkResyncs {
				t.Errorf("a resync ran: %d, want %d", got, linkResyncs)
			}
			t.Logf("%s: daemon log after restart:\n%s", variant, d2.out.String())
		})
	}
}

// SCENARIO 3 (I2): the cloud folder (and then the whole remote) disappears, and
// a wiped (empty) cloud folder: the sync must fail without deleting anything
// locally and without treating the cloud as empty; it recovers when it is back.
func TestFaultRemoteDisappears(t *testing.T) {
	e := env(t)
	put(t, e.local, "a.txt", "aaa")
	put(t, e.local, "sub/b.txt", "bbb")
	put(t, e.local, "c.txt", "ccc")
	e.link()
	want := map[string]string{"a.txt": "aaa", "sub/b.txt": "bbb", "c.txt": "ccc"}
	gone := e.cloud + ".gone"

	check := func(what string) {
		t.Helper()
		out, errs, code := e.cf("sync", "t")
		if code == 0 {
			t.Errorf("%s: sync exited 0\n%s%s", what, out, errs)
		}
		sameFiles(t, what+": local", files(t, e.local), want)
		if n := e.trashFiles(); n != 0 {
			t.Errorf("%s: %d file(s) went to the trash", what, n)
		}
	}

	// 1. the cloud folder is renamed away
	if err := os.Rename(e.cloud, gone); err != nil {
		t.Fatal(err)
	}
	check("cloud folder missing")
	if err := os.Rename(gone, e.cloud); err != nil {
		t.Fatal(err)
	}
	mustCF(t, e, "sync", "t")
	sameFiles(t, "cloud after it is back", files(t, e.cloud), want)

	// 2. the whole remote root is renamed away
	if err := os.Rename(e.remote, e.remote+".gone"); err != nil {
		t.Fatal(err)
	}
	check("remote root missing")
	if err := os.Rename(e.remote+".gone", e.remote); err != nil {
		t.Fatal(err)
	}

	// 3. the cloud folder is there but empty (no marker): not "everything was deleted"
	if err := os.Rename(e.cloud, gone); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(e.cloud, 0o700); err != nil {
		t.Fatal(err)
	}
	check("cloud folder wiped")
	if err := os.RemoveAll(e.cloud); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(gone, e.cloud); err != nil {
		t.Fatal(err)
	}
	put(t, e.local, "d.txt", "ddd")
	want["d.txt"] = "ddd"
	mustCF(t, e, "sync", "t")
	sameFiles(t, "cloud after recovery", files(t, e.cloud), want)
	sameFiles(t, "local after recovery", files(t, e.local), want)
}

// SCENARIO 4 (I1, I2): rclone failure matrix through the wrapper. Each failure
// must leave both sides and the trash untouched, report a non-zero result and
// never start a resync; the next normal sync works.
func TestFaultRcloneFailureMatrix(t *testing.T) {
	cases := []struct {
		name, mode, stderr string
		wantText           string // in the sync output (lower case)
	}{
		{"exit1-plain", "exit 1", "Failed to bisync: something odd", "exit code 1"},
		{"exit2-critical", "exit 2", "ERROR : Bisync critical error: boom\nERROR : Bisync aborted. Must run --resync to recover.", "repair"},
		{"exit7-access", "exit 7", "ERROR : Bisync critical error: path1 check file check failed: Access test failed: Path1 count 0, Path2 count 1 - RCLONE_TEST", "access check"},
		{"exit9-out-of-sync", "exit 9", "ERROR : Bisync critical error: out of sync, run --resync", "re-link"},
		{"killed", "kill", "", killedText},
		{"garbage-json", "exit 1", "{\"level\":\"error\",\"msg\":\x01\x02 not json {{{\n\xff\xfe\n{\"time\":", "exit code 1"},
	}
	for name, mode := range extraFailures { // endings only one system has
		cases = append(cases, struct {
			name, mode, stderr string
			wantText           string
		}{name, mode.mode, "", mode.wantText})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := env(t)
			e.useWrapper()
			put(t, e.local, "a.txt", "aaa")
			put(t, e.local, "b.txt", "bbb")
			e.link()
			linkResyncs := e.resyncs()
			want := map[string]string{"a.txt": "aaa", "b.txt": "bbb"}

			e.setMode(c.mode, c.stderr)
			out, errs, code := e.cf("sync", "t")
			if code == 0 {
				t.Errorf("sync exited 0 on a failing rclone\n%s%s", out, errs)
			}
			if !strings.Contains(strings.ToLower(out+errs), c.wantText) {
				t.Errorf("output does not mention %q:\n%s%s", c.wantText, out, errs)
			}
			t.Logf("exit %d: %s", code, strings.TrimSpace(out+errs))
			sameFiles(t, "local", files(t, e.local), want)
			sameFiles(t, "cloud", files(t, e.cloud), want)
			if n := e.trashFiles(); n != 0 {
				t.Errorf("%d file(s) in the trash", n)
			}
			if got := e.resyncs(); got != linkResyncs {
				t.Errorf("a failure triggered a resync: %d vs %d", got, linkResyncs)
			}

			// the pair is not stuck forever: a good sync still works
			e.setMode("", "")
			put(t, e.local, "after.txt", "after")
			mustCF(t, e, "sync", "t")
			want["after.txt"] = "after"
			sameFiles(t, "cloud after recovery", files(t, e.cloud), want)
		})
	}
}

// SCENARIO 5a (I8): names that differ only by case. Both sides are case-sensitive
// on Linux, so Report.txt and report.txt are two files. The first link treats
// them as two different names (no conflict); a later sync keeps both on both
// sides and is stable (no growth of conflict/copy files).
//
// On Windows report.txt and REPORT.txt are one file (caselessNames): the first
// link stops until both sides spell the name alike. The two later edits are a
// conflict of one file: the older one may then be in the trash.
func TestFaultCaseCollision(t *testing.T) {
	e := env(t)
	put(t, e.local, "Report.txt", "local capital R")
	put(t, e.cloud, "report.txt", "cloud lower r")
	if caselessNames {
		_, errs, code := e.cf("link", "--yes", "t")
		if code == 0 || !strings.Contains(errs, "Give both the same spelling") || strings.Contains(errs, "marker file") {
			t.Fatalf("link of one name in two spellings: exit %d\n%s", code, errs)
		}
		sameFiles(t, "this computer after the stop", files(t, e.local), map[string]string{"Report.txt": "local capital R"})
		sameFiles(t, "the cloud after the stop", files(t, e.cloud), map[string]string{"report.txt": "cloud lower r"})
		// The user gives the file of this computer a name of its own.
		if err := os.Rename(filepath.Join(e.local, "Report.txt"), filepath.Join(e.local, "Report here.txt")); err != nil {
			t.Fatal(err)
		}
	}
	e.link()
	want := map[string]string{"Report.txt": "local capital R", "report.txt": "cloud lower r"}
	t.Logf("after link, local: %v cloud: %v", keys(files(t, e.local)), keys(files(t, e.cloud)))
	assertKept(t, e, want)

	// edit each one on a different side, add a third differing only by case
	put(t, e.local, "report.txt", "local lower r edit") // arrives from the cloud side first
	put(t, e.cloud, "REPORT.txt", "cloud upper")
	mustCF(t, e, "sync", "t")
	mustCF(t, e, "sync", "t")
	l, c := files(t, e.local), files(t, e.cloud)
	t.Logf("after edits, local: %v cloud: %v", keys(l), keys(c))
	assertKept(t, e, map[string]string{"Report.txt": "local capital R", "REPORT.txt": "cloud upper"})
	// the divergent report.txt (edited locally, unchanged in the cloud) must not vanish
	for side, m := range map[string]map[string]string{"local": l, "cloud": c} {
		found := false
		for _, v := range m {
			found = found || v == "local lower r edit"
		}
		if !found && !(caselessNames && e.trashHolds("local lower r edit")) {
			t.Errorf("%s lost the content %q: %v", side, "local lower r edit", m)
		}
	}
	if n := e.trashFiles(); n != 0 {
		t.Logf("trash holds %d file(s) (overwritten versions, kept by design)", n)
	}
}

// assertKept: every wanted content exists on both sides (the name may be changed
// by a conflict rename but the content must not be lost) and the sides are equal.
func assertKept(t *testing.T, e *testEnv, want map[string]string) {
	t.Helper()
	l, c := files(t, e.local), files(t, e.cloud)
	for side, m := range map[string]map[string]string{"local": l, "cloud": c} {
		for name, content := range want {
			if m[name] != content {
				found := false
				for _, v := range m {
					found = found || v == content
				}
				if !found {
					t.Errorf("%s lost %s (%q): %v", side, name, content, m)
				}
			}
		}
	}
	if !mapsEqual(l, c) {
		t.Errorf("sides differ.\nlocal: %v\ncloud: %v", l, c)
	}
}

// SCENARIO 5b (I8): NFC vs NFD spelling of the same name ("é" as one code point
// vs e + combining accent; Apple clients write NFD, Linux tools usually NFC).
// Observed with rclone 1.75.2 bisync, which compares names normalized:
//   - first link: the two spellings are ONE name with different content, so it is
//     a conflict: the cloud's file keeps the name (here in its NFD spelling is
//     downloaded) and the local one becomes "café.local-copy.txt". Both kept.
//   - editing the existing file under its real name later syncs normally.
//   - if a second file with the other spelling is then created next to it
//     locally, bisync sees one name: only one of the two is uploaded; the cloud's
//     previous content is overwritten in the cloud, and the other local file stays
//     local only. The daemon reports it (history entry of kind error and a
//     notification, FX-1) without renaming anything. The sides then differ, but no content is lost: every
//     version is still on disk on at least one side.
func TestFaultUnicodeNormalization(t *testing.T) {
	nfc, nfd := "caf\u00e9.txt", "cafe\u0301.txt"
	if !utf8.ValidString(nfc) || nfc == nfd {
		t.Fatal("bad test names")
	}
	e := env(t)
	put(t, e.local, nfc, "local NFC")
	put(t, e.cloud, nfd, "cloud NFD")
	put(t, e.local, "plain.txt", "p")
	e.link()
	t.Logf("after link, local: %q cloud: %q", keys(files(t, e.local)), keys(files(t, e.cloud)))
	assertKept(t, e, map[string]string{nfc: "local NFC", nfd: "cloud NFD", "plain.txt": "p"})
	if len(files(t, e.local)) != 3 {
		t.Errorf("expected 3 files after link, got %q", keys(files(t, e.local)))
	}

	// edit the file that exists locally under the cloud's spelling
	put(t, e.local, nfd, "cloud NFD edited")
	mustCF(t, e, "sync", "t")
	mustCF(t, e, "sync", "t")
	assertKept(t, e, map[string]string{nfd: "cloud NFD edited", nfc: "local NFC", "plain.txt": "p"})

	// the other spelling next to it: nothing may be lost anywhere, and the
	// daemon (whose watcher sees the new file) must warn instead of renaming.
	d := e.startDaemon()
	put(t, e.local, nfc, "second spelling")
	mustCF(t, e, "sync", "t")
	mustCF(t, e, "sync", "t")
	waitFor(t, 15*time.Second, "the same-name warning in the history", func() bool {
		out, _, _ := e.cf("log", "--kind", "error")
		return strings.Contains(out, "have names that look the same") && strings.Contains(out, "rename one")
	})
	d.stop()
	if _, ok := files(t, e.local)[nfc]; !ok {
		t.Errorf("the NFC file was renamed or removed locally: %q", keys(files(t, e.local)))
	}
	if _, ok := files(t, e.local)[nfd]; !ok {
		t.Errorf("the NFD file was renamed or removed locally: %q", keys(files(t, e.local)))
	}
	l, c := files(t, e.local), files(t, e.cloud)
	t.Logf("after second spelling, local: %q cloud: %q", keys(l), keys(c))
	for _, content := range []string{"cloud NFD edited", "local NFC", "second spelling", "p"} {
		found := false
		for _, m := range []map[string]string{l, c} {
			for _, v := range m {
				found = found || v == content
			}
		}
		if !found {
			t.Errorf("content %q is on neither side: local %v cloud %v", content, l, c)
		}
	}
	if n := e.trashFiles(); n != 0 {
		t.Logf("trash holds %d file(s)", n)
	}
}

// SCENARIO 6 (D-040, I1): folder toggles (units mode). Kill the daemon during a
// unit's run; the restart must finish that unit and leave the other unit and
// the root alone (no resync, no change to the untouched folder).
func TestFaultKillDuringUnitRun(t *testing.T) {
	e := env(t)
	e.useWrapper()
	put(t, e.local, "root.txt", "root")
	put(t, e.local, "A/a.txt", "a")
	put(t, e.local, "B/b.txt", "b")
	e.link()
	d := e.startDaemon()
	foldersEnable(t, e)
	enableResyncs := e.resyncs()
	waitFor(t, 20*time.Second, "units mode", func() bool {
		out, _, _ := e.cf("folders", "t")
		return strings.Contains(out, "folder by folder")
	})
	time.Sleep(1500 * time.Millisecond)

	e.setMode("slow", "")
	n := len(e.calls())
	want := map[string]string{"root.txt": "root", "A/a.txt": "a", "B/b.txt": "b"}
	for i := 0; i < 4; i++ {
		name := fmt.Sprintf("A/big%d.bin", i)
		put(t, e.local, name, bulk(40_000)+name)
		want[name] = bulk(40_000) + name
	}
	put(t, e.cloud, "B/from-cloud.txt", "cloud made")
	want["B/from-cloud.txt"] = "cloud made"
	mustCF(t, e, "sync", "t")
	e.waitSlowBisync(n)
	if mapsEqual(files(t, e.cloud), want) {
		t.Fatal("precondition: the unit run already finished, so the kill would not be mid-run")
	}
	d.kill()

	e.setMode("", "")
	d2 := e.startDaemon()
	t.Logf("daemon 1 log:\n%s", d.out.String())
	e.convergedTo(120*time.Second, want)
	out := mustCF(t, e, "folders", "t")
	t.Logf("folders after recovery:\n%s", out)
	if strings.Contains(strings.ToLower(out), "blocked") || strings.Contains(strings.ToLower(out), "error") {
		t.Errorf("a folder is in a bad state after recovery:\n%s", out)
	}
	d2.stop()
	t.Logf("daemon 2 log:\n%s", d2.out.String())
	if got := e.resyncs(); got != enableResyncs {
		t.Errorf("a resync ran after the kill: %d vs %d (enable)\n%v", got, enableResyncs, e.calls())
	}
	if n := e.trashFiles(); n != 0 {
		t.Errorf("%d file(s) in the local trash", n)
	}
}
