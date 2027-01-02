package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/syncer"
)

// SAFETY: every test runs with HOME and all XDG dirs inside t.TempDir() and a
// private rclone config that defines only a testremote (an alias of a local
// directory). The user's rclone config and remotes are never used.

type testEnv struct {
	root, home, local, remote, rc, cfg string
	run                                string     // the daemon's runtime folder
	logs                               *lockedBuf // the daemon's journal of the last startDaemon
}

// testRoot is the folder of a test's environment. On Windows it is a short one:
// the daemon's socket path and rclone's state names may not be long, and
// t.TempDir carries the name of the test.
func testRoot(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "windows" {
		return t.TempDir()
	}
	root, err := os.MkdirTemp("", "cf")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	return root
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	root := testRoot(t)
	e := &testEnv{root: root, home: filepath.Join(root, "h"), local: filepath.Join(root, "loc"),
		remote: filepath.Join(root, "rem"), rc: filepath.Join(root, "rc.conf"), cfg: filepath.Join(root, "c.toml")}
	for _, d := range []string{e.home, e.local, filepath.Join(e.remote, "CF")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", e.home)
	// Windows takes the home folder and the base of its own folders from these.
	t.Setenv("USERPROFILE", e.home)
	testHome(t, e.home)
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "la"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xc"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "xs"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "xd"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "xk"))
	e.run = filepath.Join(root, "xr", "cloudferry")
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(root, "xr"))
	for _, k := range []string{"RCLONE_CONFIG", "RCLONE_FORCE", "RCLONE_MAX_DELETE"} {
		t.Setenv(k, "")
	}
	e.writeConfig(t, e.local)
	return e
}

func (e *testEnv) writeConfig(t *testing.T, local string) {
	t.Helper()
	body := fmt.Sprintf("[daemon]\nrclone_config = %q\n\n[[pair]]\nname = \"t\"\nlocal = %q\nprovider = \"icloud\"\nremote = \"testremote\"\nremote_path = \"CF\"\ndebounce = \"1s\"\nmax_wait = \"2s\"\n", e.rc, local)
	if err := os.WriteFile(e.cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// needRclone skips without rclone and refuses to go on unless the private
// config defines exactly the one remote testremote:.
func (e *testEnv) needRclone(t *testing.T) {
	t.Helper()
	path, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("rclone is not installed")
	}
	conf := fmt.Sprintf("[testremote]\ntype = alias\nremote = %s\n", e.remote)
	if err := os.WriteFile(e.rc, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(path, "--config", e.rc, "listremotes")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + e.home}
	out, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(out)) != "testremote:" {
		t.Fatalf("SAFETY: private rclone config does not list exactly testremote: (%q, %v)", out, err)
	}
}

func (e *testEnv) cf(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(append([]string{args[0], "--config", e.cfg}, args[1:]...), &out, &errb)
	return code, out.String(), errb.String()
}

func (e *testEnv) put(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (e *testEnv) statePath() string {
	return filepath.Join(e.root, "xs", "cloudferry", "pairs", "t.json")
}

// linked builds the standard scenario: 2 local files, 1 different remote file, linked.
func (e *testEnv) linked(t *testing.T) {
	t.Helper()
	e.needRclone(t)
	e.linkFiles(t)
}

// linkFiles is linked without the testremote config.
func (e *testEnv) linkFiles(t *testing.T) {
	t.Helper()
	e.put(t, e.local, "a.txt", "aaa")
	e.put(t, e.local, "b.txt", "bbb")
	e.put(t, filepath.Join(e.remote, "CF"), "c.txt", "ccc")
	if code, out, errs := e.cf("link", "--yes", "t"); code != 0 {
		t.Fatalf("link: code %d\nstdout: %s\nstderr: %s", code, out, errs)
	}
}

func TestArgumentRules(t *testing.T) {
	bad := []struct {
		args []string
		want string
	}{
		{[]string{"link"}, "missing argument"},
		{[]string{"link", "a", "b"}, `unexpected argument "b"`},
		{[]string{"link", "icloud", "--yes"}, "flags must come before arguments"},
		{[]string{"sync", "--bogus"}, "flag provided but not defined"},
		{[]string{"status", "extra", "extra"}, `unexpected argument "extra"`},
		{[]string{"run", "x"}, `unexpected argument "x"`},
	}
	for _, tt := range bad {
		var out, errb bytes.Buffer
		if code := run(tt.args, &out, &errb); code != 2 || out.Len() != 0 || !strings.Contains(errb.String(), tt.want) {
			t.Errorf("%v: code=%d stdout=%q stderr=%q, want exit 2 and %q", tt.args, code, out.String(), errb.String(), tt.want)
		}
	}
	for _, c := range []string{"link", "run", "sync", "status"} {
		var out, errb bytes.Buffer
		if code := run([]string{c, "--help"}, &out, &errb); code != 0 || errb.Len() != 0 || !strings.Contains(out.String(), "Usage: cloudferry "+c) {
			t.Errorf("%s --help: code=%d stdout=%q stderr=%q", c, code, out.String(), errb.String())
		}
	}
}

func TestMissingAndInvalidConfig(t *testing.T) {
	e := newTestEnv(t)
	os.Remove(e.cfg)
	for _, args := range [][]string{{"status"}, {"link", "t"}} {
		code, _, errs := e.cf(args...)
		if code != 1 || !strings.Contains(errs, "there is no config file at "+e.cfg) ||
			!strings.Contains(errs, "cloudferry-app") || !strings.Contains(errs, `remote_path = "Fedora Link"`) ||
			strings.Contains(errs, "must already exist") || !strings.Contains(errs, "packaging/config.example.toml") {
			t.Errorf("%v: code=%d stderr=%q", args, code, errs)
		}
	}
	bad := fmt.Sprintf("[[pair]]\nname = \"BAD NAME\"\nlocal = %q\nprovider = \"nope\"\nremote = \"r\"\n", e.local)
	if err := os.WriteFile(e.cfg, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errs := e.cf("status")
	lines := 0
	for _, l := range strings.Split(errs, "\n") {
		if strings.HasPrefix(l, e.cfg+": ") {
			lines++
		}
	}
	if code != 1 || lines < 2 {
		t.Errorf("code=%d, problem lines=%d, stderr=%q", code, lines, errs)
	}
}

func TestLinkThenOneShotSync(t *testing.T) {
	e := newTestEnv(t)
	e.linked(t)
	rem := filepath.Join(e.remote, "CF")
	for _, f := range []string{"a.txt", "b.txt"} {
		if _, err := os.Stat(filepath.Join(rem, f)); err != nil {
			t.Errorf("remote lacks %s: %v", f, err)
		}
	}
	if _, err := os.Stat(filepath.Join(e.local, "c.txt")); err != nil {
		t.Errorf("local lacks c.txt: %v", err)
	}
	st, err := readState(e.statePath())
	if err != nil || !st.Linked || st.LinkedAt.IsZero() {
		t.Fatalf("state after link: %+v, %v", st, err)
	}
	if code, _, errs := e.cf("link", "--yes", "t"); code != 1 || !strings.Contains(errs, "already linked") {
		t.Errorf("second link must be refused: code=%d stderr=%q", code, errs)
	}
	e.put(t, e.local, "d.txt", "ddd")
	code, out, errs := e.cf("sync", "t")
	if code != 0 || !strings.Contains(out, "is in sync") {
		t.Fatalf("sync: code=%d stdout=%q stderr=%q", code, out, errs)
	}
	if b, err := os.ReadFile(filepath.Join(rem, "d.txt")); err != nil || string(b) != "ddd" {
		t.Errorf("remote d.txt: %q, %v", b, err)
	}
	if code, out, _ := e.cf("status"); code != 0 || !strings.Contains(out, "daemon not running") || !strings.Contains(out, "linked:      yes") {
		t.Errorf("status: code=%d out=%q", code, out)
	}
}

func TestUnsafeAndUnlinkedPairsAreRefused(t *testing.T) {
	e := newTestEnv(t)
	e.needRclone(t)
	link := filepath.Join(e.root, "lk")
	if err := os.Symlink(e.home, link); err != nil {
		t.Fatal(err)
	}
	// Windows refuses the link itself, before it asks where it leads; so there
	// the home folder is also given by its own name.
	refused := map[string]string{link: onWindows("must not be the home directory itself", "is a junction, link or mounted folder")}
	if runtime.GOOS == "windows" {
		refused[e.home] = "must not be the home directory itself"
	}
	for local, want := range refused {
		e.writeConfig(t, local)
		for _, c := range [][]string{{"link", "--yes", "t"}, {"sync", "t"}} {
			code, _, errs := e.cf(c...)
			if code != 1 || !strings.Contains(errs, want) {
				t.Errorf("%s %v: code=%d stderr=%q", local, c, code, errs)
			}
		}
	}
	e.writeConfig(t, e.local)
	code, _, errs := e.cf("sync", "t")
	if code != 1 || !strings.Contains(errs, "run cloudferry link t") {
		t.Errorf("sync of unlinked pair: code=%d stderr=%q", code, errs)
	}
}

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuf) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func TestDaemonSyncsAndStopsCleanly(t *testing.T) {
	e := newTestEnv(t)
	e.linked(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var logs lockedBuf
	done := make(chan int, 1)
	go func() { done <- runDaemon(ctx, []string{"--config", e.cfg}, &logs, &logs) }()

	e.put(t, e.local, "new.txt", "daemon")
	target := filepath.Join(e.remote, "CF", "new.txt")
	deadline := time.Now().Add(20 * time.Second)
	for {
		if b, err := os.ReadFile(target); err == nil && string(b) == "daemon" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("new.txt never reached the remote; log:\n%s", logs.String())
		}
		time.Sleep(200 * time.Millisecond)
	}
	if code, out, _ := e.cf("status"); code != 0 || !strings.Contains(out, fmt.Sprintf("daemon running (PID %d)", os.Getpid())) {
		t.Errorf("status while running: code=%d out=%q", code, out)
	}
	var out2, err2 bytes.Buffer
	if code := runDaemon(ctx, []string{"--config", e.cfg}, &out2, &err2); code != 1 || !strings.Contains(err2.String()+out2.String(), onWindows("another CloudFerry process", "CloudFerry is already running")) {
		t.Errorf("second run: code=%d out=%q err=%q", code, out2.String(), err2.String())
	}

	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("daemon exit code %d", code)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("daemon did not stop")
	}
	if l, err := lockPair(e.run, "t", "run"); err != nil {
		t.Errorf("lock not released: %v", err)
	} else {
		l.Release()
	}
	st, err := readState(e.statePath())
	if err != nil || st.Status == nil || st.Status.State == "" || !st.Linked {
		t.Errorf("state after stop: %+v, %v", st, err)
	}
}

func TestConfirmDeletesOnlyWhenBlockedByGuard(t *testing.T) {
	blocked := pairState{Linked: true, Status: &syncer.Status{State: syncer.StateBlocked, Outcome: engine.DeleteGuard.String()}}
	if err := checkConfirmDeletes("t", blocked); err != nil {
		t.Errorf("blocked by guard: %v", err)
	}
	for name, st := range map[string]pairState{
		"no status":      {Linked: true},
		"idle":           {Linked: true, Status: &syncer.Status{State: syncer.StateIdle, Outcome: "OK"}},
		"other block":    {Linked: true, Status: &syncer.Status{State: syncer.StateBlocked, Outcome: "AccessCheckFailed"}},
		"same names":     {Linked: true, Status: &syncer.Status{State: syncer.StateBlocked, Outcome: "DuplicateNames"}},
		"guard but idle": {Linked: true, Status: &syncer.Status{State: syncer.StateIdle, Outcome: "DeleteGuard"}},
	} {
		if err := checkConfirmDeletes("t", st); err == nil || !strings.Contains(err.Error(), "not blocked by the delete guard") {
			t.Errorf("%s: err = %v, want a refusal", name, err)
		}
	}
	var out, errb bytes.Buffer
	if code := run([]string{"sync", "--confirm-deletes"}, &out, &errb); code != 2 || !strings.Contains(errb.String(), "exactly one pair") {
		t.Errorf("no pair: code=%d stderr=%q", code, errb.String())
	}
}

func TestStatusShowsWouldDelete(t *testing.T) {
	e := newTestEnv(t) // no rclone needed: status only reads the state file
	var many []string
	for i := 0; i < 12; i++ {
		many = append(many, fmt.Sprintf("gone%02d.txt", i))
	}
	st := pairState{Linked: true, LinkedAt: time.Now(), Status: &syncer.Status{
		Name: "t", State: syncer.StateBlocked, Outcome: engine.DeleteGuard.String(),
		Reason: "too many deletes", WouldDelete: many}}
	if err := writeState(e.statePath(), st); err != nil {
		t.Fatal(err)
	}
	code, out, errs := e.cf("status")
	if code != 0 {
		t.Fatalf("status: %d %s", code, errs)
	}
	for _, want := range []string{"would have deleted", "gone00.txt", "gone09.txt", "and 2 more"} {
		if !strings.Contains(out, want) {
			t.Errorf("status output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "gone10.txt") {
		t.Errorf("list not capped:\n%s", out)
	}
}
