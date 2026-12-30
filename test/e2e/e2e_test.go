// Package e2e runs the built cloudferry binary against a local directory
// that stands in for the cloud (an rclone alias remote named testremote).
//
// SAFETY: every child process gets an explicit environment with HOME and all
// XDG dirs inside t.TempDir() and a private rclone config that defines only
// testremote. The user's rclone remotes are never reachable.
package e2e

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/testutil"
)

var (
	binPath    string
	rclonePath string
)

// The test binary also stands in for rclone (useWrapper) and, on Windows, for
// the sender of Ctrl+Break (stopDaemon).
func TestMain(m *testing.M) {
	if testutil.ProgramName() == "rclone" {
		rcloneWrapper()
		return
	}
	runStopHelper()
	os.Exit(testMain(m))
}

func testMain(m *testing.M) int {
	flag.Parse()
	if testing.Short() {
		return m.Run() // every test skips itself
	}
	p, err := exec.LookPath("rclone")
	if err != nil {
		fmt.Println("rclone is not installed: skipping end-to-end tests")
		return 0
	}
	rclonePath = p
	dir, err := os.MkdirTemp("", "cfe2e")
	if err != nil {
		fmt.Println(err)
		return 1
	}
	defer os.RemoveAll(dir)
	binPath = filepath.Join(dir, "cloudferry")
	if runtime.GOOS == "windows" {
		binPath += ".exe"
	}
	build := exec.Command("go", "build", "-o", binPath, "./cmd/cloudferry")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Printf("build failed: %v\n%s\n", err, out)
		return 1
	}
	return m.Run()
}

type testEnv struct {
	t                                *testing.T
	root, home, local, remote, cloud string
	rc, cfg                          string
	environ                          []string
	dataHome                         string
}

// env builds a fully isolated environment with one linked-ready pair "t".
func env(t *testing.T) *testEnv {
	t.Helper()
	if testing.Short() {
		t.Skip("end-to-end test skipped in -short mode")
	}
	root, err := os.MkdirTemp("", "cfe")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	e := &testEnv{t: t, root: root, home: filepath.Join(root, "h"), local: filepath.Join(root, "L"),
		remote: filepath.Join(root, "R"), rc: filepath.Join(root, "rc.conf"), cfg: filepath.Join(root, "c.toml"),
		dataHome: filepath.Join(root, "xd")}
	e.cloud = filepath.Join(e.remote, "C")
	for _, d := range []string{e.home, e.local, e.cloud, filepath.Join(root, "xr")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// Explicit environment: nothing is inherited, in particular no RCLONE_*.
	e.environ = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + e.home,
		"XDG_CONFIG_HOME=" + filepath.Join(root, "xc"),
		"XDG_STATE_HOME=" + filepath.Join(root, "xs"),
		"XDG_DATA_HOME=" + e.dataHome,
		"XDG_RUNTIME_DIR=" + filepath.Join(root, "xr"),
	}
	e.environ = append(e.environ, systemEnv(t, root, e.home)...)
	conf := fmt.Sprintf("[testremote]\ntype = alias\nremote = %s\n", e.remote)
	if err := os.WriteFile(e.rc, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	// SAFETY GUARD: refuse to go on unless the private config lists exactly testremote:.
	cmd := exec.Command(rclonePath, "--config", e.rc, "listremotes")
	cmd.Env = e.environ
	out, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(out)) != "testremote:" {
		t.Fatalf("SAFETY: private rclone config does not list exactly testremote: (%q, %v)", out, err)
	}
	body := fmt.Sprintf("[daemon]\nrclone_config = %q\n\n[[pair]]\nname = \"t\"\nlocal = %q\nprovider = \"icloud\"\n"+
		"remote = \"testremote\"\nremote_path = \"C\"\ndebounce = \"1s\"\nmax_wait = \"5s\"\npoll_interval = \"30s\"\nmax_delete_percent = 25\n", e.rc, e.local)
	if err := os.WriteFile(e.cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *testEnv) command(args ...string) *exec.Cmd {
	cmd := exec.Command(binPath, append([]string{args[0], "--config", e.cfg}, args[1:]...)...)
	cmd.Env = e.environ
	cmd.Dir = e.root
	return cmd
}

// cf runs the binary and returns stdout, stderr and the exit code.
func (e *testEnv) cf(args ...string) (string, string, int) {
	var out, errb bytes.Buffer
	cmd := e.command(args...)
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		e.t.Fatalf("running cloudferry %v: %v", args, err)
	}
	return out.String(), errb.String(), code
}

// startRun starts "cloudferry run" and returns a stop function that asks that
// PID only to stop and asserts a clean exit.
func (e *testEnv) startRun() func() {
	e.t.Helper()
	var errb bytes.Buffer
	cmd := e.command("run")
	cmd.SysProcAttr = daemonAttr()
	cmd.Stdout, cmd.Stderr = &errb, &errb
	if err := cmd.Start(); err != nil {
		e.t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		if err := stopDaemon(cmd.Process); err != nil {
			e.t.Errorf("cannot ask the daemon to stop: %v", err)
		}
		select {
		case err := <-done:
			if err != nil {
				e.t.Errorf("cloudferry run did not exit 0: %v\n%s", err, errb.String())
			}
		case <-time.After(20 * time.Second):
			_ = cmd.Process.Kill()
			<-done
			e.t.Errorf("cloudferry run did not stop within 20s\n%s", errb.String())
		}
	}
	e.t.Cleanup(func() {
		if !stopped {
			_ = cmd.Process.Kill()
			<-done
			stopped = true
		}
	})
	// wait until the daemon holds its lock (status reports it)
	waitFor(e.t, 15*time.Second, "daemon to start", func() bool {
		out, _, _ := e.cf("status", "t")
		return strings.Contains(out, "daemon running")
	})
	return stop
}

func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", timeout, what)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func put(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func hasContent(dir, name, want string) bool {
	b, err := os.ReadFile(filepath.Join(dir, name))
	return err == nil && string(b) == want
}

func exists(dir, name string) bool {
	_, err := os.Lstat(filepath.Join(dir, name))
	return err == nil
}

// files lists regular files under dir (relative path -> content), ignoring
// CloudFerry's marker file.
func files(t *testing.T, dir string) map[string]string {
	t.Helper()
	return filesRead(t, dir, os.ReadFile)
}

// filesWait and filesPause bound how often filesRead walks dir again.
const (
	filesWait  = 10 * time.Second
	filesPause = 50 * time.Millisecond
)

// errSharingViolation is Windows' ERROR_SHARING_VIOLATION: another program has
// the file open. Only Windows returns it, so it is checked only there.
const errSharingViolation = syscall.Errno(32)

// filesRead lists dir like files and reads each file with read. rclone writes
// <name>.<hash>.partial files during a sync: one can vanish between the listing
// and the read, or Windows can lock it. Then the whole walk starts again, for up
// to filesWait. No file is skipped; any other error fails at once.
func filesRead(t *testing.T, dir string, read func(string) ([]byte, error)) map[string]string {
	t.Helper()
	deadline := time.Now().Add(filesWait)
	for {
		m := map[string]string{}
		err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || info.Name() == ".cloudferry-marker" {
				return err
			}
			b, err := read(p)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(dir, p)
			m[filepath.ToSlash(rel)] = string(b)
			return nil
		})
		if err == nil {
			return m
		}
		if !transient(err) || time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(filesPause)
	}
}

// transient reports an error for a file that rclone may still be writing: the
// file is gone, or Windows says another program has it open.
func transient(err error) bool {
	return errors.Is(err, os.ErrNotExist) || (runtime.GOOS == "windows" && errors.Is(err, errSharingViolation))
}

func TestFilesReadsAgainWhenAFileVanishes(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "a.txt", "A")
	put(t, dir, "b.txt", "B")
	vanished := false
	read := func(p string) ([]byte, error) {
		if !vanished && strings.HasSuffix(p, "a.txt") {
			vanished = true
			return nil, &os.PathError{Op: "open", Path: p, Err: os.ErrNotExist}
		}
		return os.ReadFile(p)
	}
	sameFiles(t, "files after a file vanished", filesRead(t, dir, read), map[string]string{"a.txt": "A", "b.txt": "B"})
}

func mustCF(t *testing.T, e *testEnv, args ...string) string {
	t.Helper()
	out, errs, code := e.cf(args...)
	if code != 0 {
		t.Fatalf("cloudferry %v: exit %d\nstdout: %s\nstderr: %s", args, code, out, errs)
	}
	return out
}

func (e *testEnv) link() {
	e.t.Helper()
	mustCF(e.t, e, "link", "--yes", "t")
}

func sameFiles(t *testing.T, what string, got, want map[string]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: got %v, want %v", what, got, want)
		return
	}
	for k, v := range want {
		if g, ok := got[k]; !ok || g != v {
			t.Errorf("%s: %s = %q (present %v), want %q (all: %v)", what, k, g, ok, v, got)
		}
	}
}

// UC-7
func TestUC7FirstLinkMerges(t *testing.T) {
	e := env(t)
	put(t, e.local, "a.txt", "local a")
	put(t, e.local, "b.txt", "local b")
	put(t, e.cloud, "c.txt", "cloud c")
	put(t, e.cloud, "b.txt", "cloud b")
	e.link()
	want := map[string]string{"a.txt": "local a", "c.txt": "cloud c", "b.txt": "cloud b", "b.local-copy.txt": "local b"}
	sameFiles(t, "local", files(t, e.local), want)
	sameFiles(t, "cloud", files(t, e.cloud), want)
}

// UC-1
func TestUC1LaptopToCloud(t *testing.T) {
	e := env(t)
	put(t, e.local, "a.txt", "one")
	e.link()
	stop := e.startRun()
	put(t, e.local, "new.txt", "brand new")
	put(t, e.local, "a.txt", "edited")
	waitFor(t, 20*time.Second, "local changes in the cloud", func() bool {
		return hasContent(e.cloud, "new.txt", "brand new") && hasContent(e.cloud, "a.txt", "edited")
	})
	stop()
}

// UC-2
func TestUC2CloudToLaptop(t *testing.T) {
	e := env(t)
	put(t, e.local, "a.txt", "one")
	e.link()
	stop := e.startRun()
	put(t, e.cloud, "from-phone.txt", "hi")
	mustCF(t, e, "sync")
	waitFor(t, 20*time.Second, "cloud file locally", func() bool {
		return hasContent(e.local, "from-phone.txt", "hi")
	})
	stop()
}

// UC-3
func TestUC3OfflineCatchUp(t *testing.T) {
	e := env(t)
	put(t, e.local, "a.txt", "one")
	e.link()
	put(t, e.local, "made-offline.txt", "off")
	put(t, e.local, "a.txt", "edited offline")
	stop := e.startRun()
	waitFor(t, 20*time.Second, "offline changes in the cloud", func() bool {
		return hasContent(e.cloud, "made-offline.txt", "off") && hasContent(e.cloud, "a.txt", "edited offline")
	})
	stop()
}

// UC-4: both sides edited; the newer (cloud) version wins on both sides and the
// older (local) version is in CloudFerry's trash (D-051, default conflicts = "newest").
func TestUC4Conflict(t *testing.T) {
	e := env(t)
	put(t, e.local, "doc.txt", "original")
	e.link()
	put(t, e.local, "doc.txt", "local edit")
	put(t, e.cloud, "doc.txt", "cloud edit")
	future := time.Now().Add(time.Minute)
	if err := os.Chtimes(filepath.Join(e.cloud, "doc.txt"), future, future); err != nil {
		t.Fatal(err)
	}
	mustCF(t, e, "sync", "t")
	for name, dir := range map[string]string{"local": e.local, "cloud": e.cloud} {
		if !hasContent(dir, "doc.txt", "cloud edit") {
			t.Errorf("%s: doc.txt should hold the newer (cloud) content; files: %v", name, files(t, dir))
		}
	}
	for _, f := range files(t, e.local) {
		if strings.Contains(f, "conflict") {
			t.Errorf("a conflict copy is left on this computer: %v", files(t, e.local))
		}
	}
	found := false
	filepath.Walk(filepath.Join(e.dataHome, "cloudferry", "trash", "t"), func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && filepath.Base(p) == "doc.txt" {
			b, _ := os.ReadFile(p)
			found = found || string(b) == "local edit"
		}
		return nil
	})
	if !found {
		t.Errorf("the older local version is not in the trash")
	}
}

// UC-5
func TestUC5DeletesAndGuard(t *testing.T) {
	e := env(t)
	// 20 files: large enough that the 25 % rule applies (fewer than 5 deletes never trip, D-045).
	var names []string
	for i := 1; i <= 20; i++ {
		names = append(names, fmt.Sprintf("f%d.txt", i))
	}
	for _, n := range names {
		put(t, e.local, n, "content "+n)
	}
	e.link()
	if len(files(t, e.cloud)) != 20 {
		t.Fatalf("cloud after link: %v", files(t, e.cloud))
	}

	// One delete (5 %) passes.
	os.Remove(filepath.Join(e.local, "f1.txt"))
	mustCF(t, e, "sync", "t")
	if exists(e.cloud, "f1.txt") {
		t.Error("f1.txt should be gone from the cloud")
	}

	// Seven more (7 of 19 = 37 %, and 5 or more) are stopped by the guard.
	for _, n := range names[1:8] {
		os.Remove(filepath.Join(e.local, n))
	}
	out, errs, code := e.cf("sync", "t")
	if code == 0 {
		t.Errorf("guarded sync exited 0\nstdout: %s\nstderr: %s", out, errs)
	}
	st, _, _ := e.cf("status", "t")
	if !strings.Contains(strings.ToLower(st), "blocked") {
		t.Errorf("status does not show the pair blocked:\n%s", st)
	}
	for _, n := range names[1:8] {
		if !strings.Contains(st, n) {
			t.Errorf("status does not list %s:\n%s", n, st)
		}
		if !exists(e.cloud, n) {
			t.Errorf("%s was deleted in the cloud although the guard should block", n)
		}
	}
	mustCF(t, e, "sync", "--confirm-deletes", "t")
	for _, n := range names[:8] {
		if exists(e.cloud, n) {
			t.Errorf("%s should be gone from the cloud after --confirm-deletes", n)
		}
	}

	// A file removed locally by a sync lands in the local trash.
	os.Remove(filepath.Join(e.cloud, "f20.txt"))
	mustCF(t, e, "sync", "t")
	if exists(e.local, "f20.txt") {
		t.Error("f20.txt should be gone locally")
	}
	trash := filepath.Join(e.dataHome, "cloudferry", "trash", "t")
	found := false
	filepath.Walk(trash, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.Contains(info.Name(), "f20") {
			if b, _ := os.ReadFile(p); string(b) == "content f20.txt" {
				found = true
			}
		}
		return nil
	})
	if !found {
		t.Errorf("f20.txt not found in trash %s", trash)
	}
}
