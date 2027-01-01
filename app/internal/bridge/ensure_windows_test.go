package bridge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// The test program plays three parts: a fake cloudferry.exe, the app that
// starts it, and an rclone that can be made slow.
const (
	helperApp  = "CF_APP_TEST_APP"  // the folder to start the daemon from
	helperFake = "CF_APP_TEST_FAKE" // cloudferry.exe is a fake daemon
)

func TestMain(m *testing.M) {
	name := strings.ToLower(filepath.Base(os.Args[0]))
	switch {
	case name == "rclone.exe":
		rcloneWrapper()
	case name == daemonExe && os.Getenv(helperFake) != "":
		fakeDaemonProgram()
	case os.Getenv(helperApp) != "":
		appProgram(os.Getenv(helperApp))
	}
	os.Exit(m.Run())
}

// fakeDaemonProgram says what it got from Windows and then only waits.
func fakeDaemonProgram() {
	kernel32 := windows.NewLazySystemDLL("kernel32.dll")
	var pids [8]uint32
	n, _, _ := kernel32.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	window, _, _ := kernel32.NewProc("GetConsoleWindow").Call()
	wd, _ := os.Getwd()
	fmt.Fprintf(os.Stderr, "args=%q console=%t visible=%t dir=%s\n", os.Args[1:], n > 0, window != 0 && windows.IsWindowVisible(windows.HWND(window)), wd)
	time.Sleep(2 * time.Minute)
	os.Exit(0)
}

// appProgram starts the daemon as the app does and waits to be killed.
func appProgram(dir string) {
	d, err := startDaemon(dir, filepath.Join(dir, "log"))
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	fmt.Println(d.(*child).cmd.Process.Pid)
	time.Sleep(2 * time.Minute)
	os.Exit(0)
}

// rcloneWrapper runs the real rclone (named in the file "real" next to it),
// slowly for a bisync while the file "slow" is there, and logs each bisync.
func rcloneWrapper() {
	ctl := filepath.Dir(os.Args[0])
	real, err := os.ReadFile(filepath.Join(ctl, "real"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "wrapper:", err)
		os.Exit(99)
	}
	args := os.Args[1:]
	if slices.Contains(args, "bisync") {
		if _, err := os.Stat(filepath.Join(ctl, "slow")); err == nil {
			args = append(args, "--bwlimit", "60k")
		}
		f, err := os.OpenFile(filepath.Join(ctl, "calls.log"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
		if err != nil {
			os.Exit(99)
		}
		fmt.Fprintln(f, strings.Join(args, " "))
		_ = f.Close()
	}
	signal.Notify(make(chan os.Signal, 1), os.Interrupt) // rclone decides when to end
	cmd := exec.Command(string(real), args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		fmt.Fprintln(os.Stderr, "wrapper:", err)
		os.Exit(99)
	}
	os.Exit(cmd.ProcessState.ExitCode())
}

func copyProgram(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err != nil || cerr != nil {
		t.Fatal(err, cerr)
	}
}

// shortDir is a folder whose paths are short enough for a socket.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "cfa")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for range 50 { // a killed program's file stays locked for a moment
			if os.RemoveAll(dir) == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
	return dir
}

func eventually(t *testing.T, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); !ok(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timed out after %v waiting for %s", limit, what)
		}
	}
}

func readFile(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

func alive(pid int) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	r, err := windows.WaitForSingleObject(h, 0)
	return err == nil && r == uint32(windows.WAIT_TIMEOUT)
}

func kill(t *testing.T, pid int) {
	t.Helper()
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if err := windows.TerminateProcess(h, 1); err != nil {
		t.Fatal(err)
	}
	_, _ = windows.WaitForSingleObject(h, 10_000)
}

func TestWindowsStartsOnlyTheDaemonOfItsOwnFolder(t *testing.T) {
	own, other := shortDir(t), shortDir(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	copyProgram(t, self, filepath.Join(other, daemonExe))
	t.Setenv(helperFake, "1")
	t.Setenv("PATH", other+";"+os.Getenv("PATH"))
	t.Chdir(other)
	for _, dir := range []string{own, "."} {
		d, err := startDaemon(dir, filepath.Join(own, "log"))
		if err == nil {
			t.Fatalf("%s: started %v", dir, d.(*child).cmd.Path)
		}
		if dir == own && !strings.Contains(err.Error(), "cloudferry.exe is missing") {
			t.Errorf("error = %v", err)
		}
	}
}

// A setup that was cut off leaves its marker: no daemon of a mixed set starts.
func TestWindowsStartsNoDaemonWhileTheSetupIsCutOff(t *testing.T) {
	dir := shortDir(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	copyProgram(t, self, filepath.Join(dir, daemonExe))
	t.Setenv(helperFake, "1")
	if err := os.WriteFile(filepath.Join(dir, "update.pending"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	o := DaemonOptions{Dir: dir, LogDir: filepath.Join(dir, "log")}
	if d, err := o.start()(); err == nil || err.Error() != interruptedText {
		t.Fatalf("started %v, error %v", d, err)
	}
}

// The daemon runs on a console of its own that nobody sees, writes its log
// into a file, and stays when the app ends.
func TestWindowsAppLeavesTheDaemonRunning(t *testing.T) {
	dir := shortDir(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	copyProgram(t, self, filepath.Join(dir, daemonExe))
	app := exec.Command(self)
	app.Env = append(os.Environ(), helperApp+"="+dir, helperFake+"=1")
	out, err := app.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Process.Kill(); _ = app.Wait() })
	line := make([]byte, 100)
	n, err := out.Read(line)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(line[:n])))
	if err != nil {
		t.Fatalf("the app said %q", line[:n])
	}
	t.Cleanup(func() {
		if alive(pid) {
			kill(t, pid)
		}
	})
	log := filepath.Join(dir, "log", daemonLog)
	eventually(t, 30*time.Second, "the daemon's log", func() bool { return strings.HasSuffix(readFile(log), "\n") })
	if got, want := readFile(log), `args=["run"] console=true visible=false dir=`+dir; !strings.HasPrefix(got, want) {
		t.Errorf("log = %q, want %q", got, want)
	}
	_ = app.Process.Kill()
	_ = app.Wait()
	time.Sleep(time.Second)
	if !alive(pid) {
		t.Fatal("the daemon ended with the app")
	}
}

// Only "it does not exist" says that no daemon holds the lock. Every other
// failure is an error, and then no daemon is started.
func TestWindowsDaemonLockThatCannotBeReadIsNotFree(t *testing.T) {
	dir := shortDir(t)
	lock := filepath.Join(dir, "+daemon.lock")
	look := func(what, runtimeDir string, locked, fails bool) {
		t.Helper()
		got, err := daemonLocked(runtimeDir)
		if got != locked || (err != nil) != fails {
			t.Errorf("%s: locked %v, error %v", what, got, err)
		}
	}
	look("no folder", filepath.Join(dir, "none"), false, false)
	look("no file", dir, false, false)
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	look("free", dir, false, false)
	held, err := os.Open(lock)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.LockFileEx(windows.Handle(held.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{Offset: 1 << 30}); err != nil {
		t.Fatal(err)
	}
	look("held", dir, true, false)
	_ = held.Close()
	// A lock file that cannot be opened: a link to itself.
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(lock, lock); err != nil {
		t.Fatal(err)
	}
	look("cannot be opened", dir, false, true)
	// One that opens and cannot be locked: a folder.
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	look("cannot be locked", dir, false, true)
	look("a relative folder", "run", false, true)
}

func TestOpenLogSetsALargeLogAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.log")
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), maxLog+1), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"one\n", "two\n"} {
		f, err := OpenLog(dir, "a.log")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString(line)
		_ = f.Close()
	}
	if got := readFile(path); got != "one\ntwo\n" {
		t.Errorf("log = %.20q", got)
	}
	if got := len(readFile(path + ".old")); got != maxLog+1 {
		t.Errorf("old log has %d bytes", got)
	}
	if _, err := OpenLog("", "a.log"); err == nil {
		t.Error("a log in the current folder")
	}
}

// installed is a folder with the real cloudferry.exe, and an environment in
// which it uses only test folders and a local folder as the cloud.
type installed struct {
	t                    *testing.T
	root, dir, logs, ctl string
	local, cloud         string
}

func install(t *testing.T) *installed {
	t.Helper()
	root := shortDir(t)
	i := &installed{t: t, root: root, dir: filepath.Join(root, "p"), logs: filepath.Join(root, "log"), ctl: filepath.Join(root, "ctl"),
		local: filepath.Join(root, "L"), cloud: filepath.Join(root, "R", "C")}
	for _, d := range []string{i.dir, i.ctl, i.local, i.cloud, filepath.Join(root, "h"), filepath.Join(root, "xc", "cloudferry")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	build := exec.Command("go", "build", "-o", filepath.Join(i.dir, daemonExe), "./cmd/cloudferry")
	build.Dir = filepath.Join("..", "..", "..") // the daemon's module
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the daemon: %v\n%s", err, out)
	}
	rclone, err := exec.LookPath("rclone")
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(i.ctl, "rclone.exe")
	copyProgram(t, self, wrapper)
	rc := filepath.Join(root, "rc.conf")
	write := func(path, content string) {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(i.ctl, "real"), rclone)
	write(rc, fmt.Sprintf("[testremote]\ntype = alias\nremote = %s\n", filepath.Dir(i.cloud)))
	// SAFETY GUARD: the private config lists exactly testremote:.
	out, err := exec.Command(rclone, "--config", rc, "listremotes").Output()
	if err != nil || strings.TrimSpace(string(out)) != "testremote:" {
		t.Fatalf("SAFETY: listremotes = %q, %v", out, err)
	}
	write(filepath.Join(root, "xc", "cloudferry", "config.toml"), fmt.Sprintf("[daemon]\nrclone_config = %q\nrclone_path = %q\nnotifications = false\n\n"+
		"[[pair]]\nname = \"t\"\nlocal = %q\nprovider = \"icloud\"\nremote = \"testremote\"\nremote_path = \"C\"\ndebounce = \"1s\"\nmax_wait = \"5s\"\npoll_interval = \"30s\"\n",
		rc, wrapper, i.local))
	for name, sub := range map[string]string{"USERPROFILE": "h", "APPDATA": "ar", "LOCALAPPDATA": "al",
		"XDG_CONFIG_HOME": "xc", "XDG_STATE_HOME": "xs", "XDG_DATA_HOME": "xd", "XDG_RUNTIME_DIR": "xr"} {
		t.Setenv(name, filepath.Join(root, sub))
	}
	// Nothing a test leaves behind stays: stop the daemon of these folders.
	t.Cleanup(func() {
		if out, err := i.cloudferry("service", "stop"); err != nil {
			t.Errorf("service stop: %v %s", err, out)
		}
	})
	return i
}

func (i *installed) cloudferry(args ...string) (string, error) {
	out, err := exec.Command(filepath.Join(i.dir, daemonExe), args...).CombinedOutput()
	return string(out), err
}

func (i *installed) must(args ...string) {
	i.t.Helper()
	if out, err := i.cloudferry(args...); err != nil {
		i.t.Fatalf("cloudferry %v: %v\n%s", args, err, out)
	}
}

func (i *installed) client() *api.Client {
	return &api.Client{SocketPath: SocketPath(DefaultRuntimeDir())}
}

func (i *installed) daemonPID() int {
	h, err := i.client().Health()
	if err != nil {
		return 0
	}
	return h.PID
}

func (i *installed) start() Daemon {
	i.t.Helper()
	d, err := startDaemon(i.dir, i.logs)
	if err != nil {
		i.t.Fatal(err)
	}
	return d
}

func waitCode(t *testing.T, d Daemon, limit time.Duration) int {
	t.Helper()
	code, ended := exitCode(ctxFor(t, limit), d)
	if !ended {
		t.Fatalf("the daemon did not end within %v", limit)
	}
	return code
}

func ctxFor(t *testing.T, limit time.Duration) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	t.Cleanup(cancel)
	return ctx
}

// Started as the app starts it, "service stop" during a sync still ends rclone
// gently and the daemon with exit code 0.
func TestWindowsGentleStopOfADaemonTheAppStarted(t *testing.T) {
	i := install(t)
	if err := os.WriteFile(filepath.Join(i.local, "base.txt"), []byte("base"), 0o600); err != nil {
		t.Fatal(err)
	}
	i.must("link", "--yes", "t")
	calls := func() int { return strings.Count(readFile(filepath.Join(i.ctl, "calls.log")), "\n") }
	linked := calls()
	d := i.start()
	eventually(t, 60*time.Second, "the startup sync", func() bool { return i.daemonPID() != 0 && calls() > linked })
	time.Sleep(3 * time.Second)

	if err := os.WriteFile(filepath.Join(i.ctl, "slow"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	before := calls()
	big := bytes.Repeat([]byte("x"), 1<<20)
	for n := range 3 {
		for _, dir := range []string{i.local, i.cloud} {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s%d.bin", filepath.Base(dir), n)), big, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	i.must("sync", "t")
	eventually(t, 60*time.Second, "the slow sync", func() bool { return calls() > before })
	time.Sleep(3 * time.Second)
	names, _ := filepath.Glob(filepath.Join(i.cloud, "*.bin"))
	here, _ := filepath.Glob(filepath.Join(i.local, "*.bin"))
	if len(names) == 6 && len(here) == 6 {
		t.Fatal("precondition: the sync already finished")
	}

	start := time.Now()
	i.must("service", "stop")
	if code := waitCode(t, d, 5*time.Second); code != 0 {
		t.Fatalf("the daemon ended with exit code %d", code)
	}
	t.Logf("stopped after %v", time.Since(start))
	log := readFile(filepath.Join(i.logs, daemonLog))
	if !strings.Contains(log, "msg=stopped") || strings.Contains(log, "rclone was killed") {
		t.Fatalf("not a clean stop:\n%s", log)
	}
	// A killed rclone leaves its half-written files; a stopped one removes them.
	for _, dir := range []string{i.local, i.cloud} {
		if left, _ := filepath.Glob(filepath.Join(dir, "*.partial")); len(left) != 0 {
			t.Errorf("left behind: %q", left)
		}
	}
}

// Two apps or a slow start must not lead to two daemons: the second one ends by
// itself.
func TestWindowsSecondDaemonEndsByItself(t *testing.T) {
	i := install(t)
	a, b := i.start(), i.start()
	ended := make(chan int, 2)
	for _, d := range []Daemon{a, b} {
		go func() { ended <- d.Wait() }()
	}
	next := func() int {
		select {
		case code := <-ended:
			return code
		case <-time.After(60 * time.Second):
			t.Fatal("no daemon ended")
			return 0
		}
	}
	if code := next(); code == 0 {
		t.Error("the second daemon ended with exit code 0")
	}
	eventually(t, 30*time.Second, "one daemon", func() bool { return i.daemonPID() != 0 })
	first := i.daemonPID()
	if code := waitCode(t, i.start(), 60*time.Second); code == 0 {
		t.Error("a later daemon ended with exit code 0")
	}
	if got := i.daemonPID(); got != first {
		t.Errorf("PID %d answers, it was %d", got, first)
	}
	i.must("service", "stop")
	if code := next(); code != 0 {
		t.Errorf("the daemon ended with exit code %d", code)
	}
}

// EnsureDaemon with the real program: it starts it, starts it again after it
// was killed, and leaves it off after "service stop".
func TestWindowsEnsureDaemon(t *testing.T) {
	i := install(t)
	s := New(SocketPath(DefaultRuntimeDir()), &rec{})
	done := make(chan struct{})
	ctx := ctxFor(t, 3*time.Minute)
	var reports []string
	o := DaemonOptions{Dir: i.dir, LogDir: i.logs, Installing: func() bool { return false }, Report: func(m string) { reports = append(reports, m) }}
	go func() { defer close(done); EnsureDaemon(ctx, s, o) }()
	eventually(t, 60*time.Second, "the daemon", func() bool { return i.daemonPID() != 0 })
	first := i.daemonPID()
	kill(t, first)
	eventually(t, 60*time.Second, "a new daemon", func() bool { pid := i.daemonPID(); return pid != 0 && pid != first })

	// A second app finds the daemon and watches it.
	report := func(m string) { t.Errorf("report: %s", m) }
	d, runs := findDaemon(ctx, i.client(), DefaultRuntimeDir(), report)
	if d == nil || !runs {
		t.Fatalf("find = %v, %v", d, runs)
	}
	i.must("service", "stop")
	if code := waitCode(t, d, 30*time.Second); code != 0 {
		t.Errorf("the found daemon ended with exit code %d", code)
	}
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("EnsureDaemon went on after \"service stop\"")
	}
	if ctx.Err() != nil || len(reports) != 0 {
		t.Errorf("context %v, reports %q", ctx.Err(), reports)
	}
	time.Sleep(2 * time.Second)
	if pid := i.daemonPID(); pid != 0 {
		t.Errorf("a daemon runs again: PID %d", pid)
	}
	if d, runs := findDaemon(ctx, i.client(), DefaultRuntimeDir(), report); d != nil || runs {
		t.Errorf("find after the stop = %v, %v", d, runs)
	}
}
