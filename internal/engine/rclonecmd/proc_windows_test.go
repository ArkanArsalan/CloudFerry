package rclonecmd

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/fsutil"
)

// Helper processes: the test binary run with CF_PDEATHSIG_PARENT=<mode>
// (TestMain in fake_test.go).
func init() { pdeathsigParent = runWindowsHelper }

func runWindowsHelper() {
	switch os.Getenv("CF_PDEATHSIG_PARENT") {
	case "parent":
		parentHelper()
	case "console":
		consoleHelper()
	case "wait":
		waitHelper()
	case "ended":
		endedGroupHelper()
	case "no-console":
		noConsoleHelper()
	}
}

// parentHelper is the "daemon": it starts a slow rclone copy through
// startChild, prints its PID and waits to be killed.
func parentHelper() {
	c := exec.Command(os.Getenv("CF_RCLONE"), "--config", os.Getenv("CF_CONFIG"),
		"copy", os.Getenv("CF_SRC"), os.Getenv("CF_DST"), "--bwlimit", "10k")
	if err := startChild(c); err != nil {
		fmt.Println("error", err)
		os.Exit(2)
	}
	fmt.Println(c.Process.Pid)
	time.Sleep(time.Minute)
}

// waitHelper stands for rclone: it exits 7 on os.Interrupt.
func waitHelper() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt)
	if err := os.WriteFile(os.Getenv("CF_READY"), []byte("1"), 0o600); err != nil {
		os.Exit(2)
	}
	select {
	case <-ch:
		os.Exit(7)
	case <-time.After(30 * time.Second):
		os.Exit(3)
	}
}

type consoleReport struct {
	ConsoleVisible bool     // the console of the parent, shared with the child
	Windows        []string // visible windows that appeared, whoever owns them
	Exit           int      // of the child, after terminate
	Error          string
}

var procTestConsoleWindow = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleWindow")

// consoleHelper starts a child through startChild, looks for windows and stops
// the child with terminate.
func consoleHelper() {
	var rep consoleReport
	defer func() {
		b, _ := json.Marshal(rep)
		fmt.Println(string(b))
	}()
	ready := os.Getenv("CF_READY")
	before := visibleWindows()
	c := exec.Command(os.Args[0])
	c.Env = append(os.Environ(), "CF_PDEATHSIG_PARENT=wait")
	newConsole := os.Getenv("CF_CHILD_NEW_CONSOLE") != ""
	if newConsole { // the control: a child that does open a window
		c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE}
	}
	if err := startChild(c); err != nil {
		rep.Error = err.Error()
		return
	}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(end) {
			_ = c.Process.Kill()
			_ = c.Wait()
			rep.Error = "child not ready"
			return
		}
	}
	time.Sleep(time.Second) // a window shows a moment after its process starts
	if w, _, _ := procTestConsoleWindow.Call(); w != 0 {
		rep.ConsoleVisible = windows.IsWindowVisible(windows.HWND(w))
	}
	// A terminal program would own its window itself, so every new one counts.
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		for w, about := range visibleWindows() {
			if _, ok := before[w]; !ok {
				rep.Windows = append(rep.Windows, about)
			}
		}
		if !newConsole || len(rep.Windows) > 0 || time.Now().After(end) {
			break
		}
	}
	if err := terminate(c.Process); err != nil {
		rep.Error = err.Error()
	}
	_ = c.Wait()
	rep.Exit = c.ProcessState.ExitCode()
}

// endedGroupHelper asks Windows for a Ctrl+Break to a process group that has
// ended and reports who gets it. It runs on a console of its own, so that
// nothing else can be reached.
func endedGroupHelper() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt)
	for _, state := range []string{"not waited for", "waited for"} {
		c := exec.Command("cmd", "/c", "exit 0")
		c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
		if err := c.Start(); err != nil {
			fmt.Println("error", err)
			return
		}
		pid := c.Process.Pid
		if state == "waited for" {
			_ = c.Wait()
		} else {
			time.Sleep(2 * time.Second)
		}
		err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(pid))
		got := false
		select {
		case <-ch:
			got = true
		case <-time.After(2 * time.Second):
		}
		fmt.Printf("%s: error %v, reached this process %v\n", state, err, got)
	}
}

// noConsoleHelper has no console. It first asks a cmd.exe that says nothing for
// one, then the real one.
func noConsoleHelper() {
	script := consoleScript
	consoleWait, consoleScript = time.Second, "pause>nul"
	start := time.Now()
	err := ensureConsole()
	fmt.Printf("silent: %v after %v, consoles %d\n", err, time.Since(start).Round(time.Second), len(consoleProcesses()))
	// The real one, which first writes down the folder it runs in.
	consoleWait, consoleScript = 10*time.Second, "cd>%CF_CWD%&"+script
	err = ensureConsole()
	cwd, _ := os.ReadFile(os.Getenv("CF_CWD"))
	system, _ := windows.GetSystemDirectory()
	fmt.Printf("real: %v, on a console %v, in the system folder %v\n", err, len(consoleProcesses()) > 0,
		strings.EqualFold(strings.TrimSpace(string(cwd)), system))
}

// ensureConsole gives up on a cmd.exe that never has its console, and runs the
// real one in the system folder, not in a folder it would keep in use.
func TestWindowsConsoleWaitEnds(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "CF_PDEATHSIG_PARENT=no-console", "CF_CWD="+filepath.Join(t.TempDir(), "cwd"))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS}
	out, err := cmd.Output()
	// The wait is one second; a loaded machine takes longer to end cmd.exe.
	want := regexp.MustCompile(`^silent: cmd\.exe had no console after 1s after [1-5]s, consoles 0\nreal: <nil>, on a console true, in the system folder true\n$`)
	if err != nil || !want.Match(out) {
		t.Fatalf("got %q (%v)\nwant %s", out, err, want)
	}
}

// visibleWindows maps each visible window to its owner and class.
func visibleWindows() map[windows.HWND]string {
	found := map[windows.HWND]string{}
	cb := windows.NewCallback(func(w windows.HWND, _ uintptr) uintptr {
		if windows.IsWindowVisible(w) {
			var pid uint32
			_, _ = windows.GetWindowThreadProcessId(w, &pid)
			class := make([]uint16, 256)
			n, _ := windows.GetClassName(w, &class[0], int32(len(class)))
			found[w] = fmt.Sprintf("%d %s", pid, windows.UTF16ToString(class[:n]))
		}
		return 1
	})
	_ = windows.EnumWindows(cb, unsafe.Pointer(nil))
	return found
}

// winRclone is the only way these tests run the real rclone: local folders
// under a temporary directory and a private empty config.
type winRclone struct {
	t                                        *testing.T
	exe, cfg                                 string
	base, local, cloud, work, trash, filters string
}

func newWinRclone(t *testing.T) *winRclone {
	t.Helper()
	exe, err := exec.LookPath("rclone")
	if err != nil {
		t.Fatal("rclone is not installed: ", err)
	}
	base := t.TempDir()
	for _, v := range []string{"APPDATA", "LOCALAPPDATA", "USERPROFILE"} {
		t.Setenv(v, filepath.Join(base, "profile"))
	}
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(strings.ToUpper(name), "RCLONE_") {
			t.Setenv(name, "")
			os.Unsetenv(name)
		}
	}
	w := &winRclone{t: t, exe: exe, base: base, cfg: filepath.Join(base, "rc.conf"),
		local: filepath.Join(base, "l"), cloud: filepath.Join(base, "r"), work: filepath.Join(base, "w"),
		trash: filepath.Join(base, "t"), filters: filepath.Join(base, "f.txt")}
	for _, d := range []string{w.local, w.cloud, w.work, w.trash} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	w.write(w.cfg, "")
	if out, code := w.run("listremotes"); code != 0 || strings.TrimSpace(out) != "" {
		t.Fatalf("SAFETY: listremotes must print nothing (exit %d): %q", code, out)
	}
	if err := WriteFilters(w.filters, []string{".cloudferry-*", "*.partial", "*.tmp"}); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *winRclone) write(path, content string) {
	w.t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *winRclone) run(args ...string) (string, int) {
	w.t.Helper()
	cmd := exec.Command(w.exe, append([]string{"--config", w.cfg}, args...)...)
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil {
		w.t.Fatal(err)
	}
	return string(out), cmd.ProcessState.ExitCode()
}

// link does what the link command does: the marker on both sides, then a resync.
func (w *winRclone) link(dest string, sides ...string) {
	w.t.Helper()
	mt := time.Now().Add(-time.Hour).Truncate(time.Second)
	for _, s := range sides {
		p := filepath.Join(s, MarkerName)
		w.write(p, "m")
		if err := os.Chtimes(p, mt, mt); err != nil {
			w.t.Fatal(err)
		}
	}
	out, code := w.run("bisync", w.local, dest, "--resync", "--check-access", "--check-filename", MarkerName,
		"--filters-file", w.filters, "--create-empty-src-dirs", "--compare", "size,modtime", "--workdir", w.work)
	if code != 0 {
		w.t.Fatalf("resync failed with %d\n%s", code, out)
	}
}

// args is what Runner.Sync passes: it has --resilient --recover, can never
// have --resync and lets a few deletes pass (effectiveMaxDelete).
func (w *winRclone) args(dest string) []string {
	return Args(engine.Request{Local: w.local, Dest: dest, WorkDir: w.work, FiltersFile: w.filters,
		MaxDeletePercent: effectiveMaxDelete(w.work, 25)}, w.trash, w.cfg)
}

// tree maps each file under root to its content.
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		files[rel] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func names(m map[string]string) []string {
	out := []string{}
	for n, c := range m {
		out = append(out, fmt.Sprintf("%s (%d bytes)", n, len(c)))
	}
	slices.Sort(out)
	return out
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); !ok(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timed out waiting for " + what)
		}
	}
}

func matches(t *testing.T, dir, pattern string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(fsutil.GlobEscape(dir), pattern))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// terminate must make the real rclone stop by itself, within the time the
// runner gives it, without leaving its lock; the next normal run recovers.
func TestWindowsGentleStop(t *testing.T) {
	w := newWinRclone(t)
	w.link(w.cloud, w.local, w.cloud)
	big := make([]byte, 50<<20)
	_, _ = rand.NewChaCha8([32]byte{1}).Read(big)
	w.write(filepath.Join(w.local, "big.bin"), string(big))

	var log bytes.Buffer
	cmd := exec.Command(w.exe, append(w.args(w.cloud), "--bwlimit", "1M")...)
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := startChild(cmd); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })

	waitFor(t, "the transfer", func() bool { return len(matches(t, w.cloud, "*.partial")) > 0 })
	time.Sleep(2 * time.Second)
	locks := matches(t, w.work, "*.lck")
	if len(locks) != 1 {
		t.Fatalf("lock files while running: %v", locks)
	}
	b, err := os.ReadFile(locks[0])
	if err != nil || lockPID(b) != cmd.Process.Pid {
		t.Fatalf("lock %q (err %v), want PID %d", b, err, cmd.Process.Pid)
	}
	if removed, err := (&Runner{}).ClearStaleLock(w.work); removed || err != nil {
		t.Fatalf("the lock of a running rclone: removed=%v err=%v", removed, err)
	}

	start := time.Now()
	if err := terminate(cmd.Process); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(DefaultStopTimeout):
		_ = cmd.Process.Kill()
		<-done
		t.Fatalf("rclone did not stop by itself within %v\n%s", DefaultStopTimeout, log.String())
	}
	t.Logf("rclone %s stopped %v after Ctrl+Break, exit code %d", w.version(), time.Since(start), cmd.ProcessState.ExitCode())
	t.Log(log.String())
	if !strings.Contains(log.String(), "Graceful shutdown completed successfully") {
		t.Fatal("rclone did not report a graceful shutdown")
	}
	if wasSignaled(cmd.ProcessState) {
		t.Error("an rclone that handled Ctrl+Break counts as signaled")
	}
	if locks := matches(t, w.work, "*.lck"); len(locks) != 0 {
		t.Fatalf("lock files left: %v", locks)
	}
	if p := matches(t, w.cloud, "*.partial"); len(p) != 0 {
		t.Fatalf("partial files left: %v", p)
	}

	out, code := w.run(w.args(w.cloud)...)
	if code != 0 {
		t.Fatalf("the next run failed with %d\n%s", code, out)
	}
	local, cloud := tree(t, w.local), tree(t, w.cloud)
	if local["big.bin"] != string(big) || cloud["big.bin"] != string(big) || len(local) != len(cloud) {
		t.Fatalf("folders differ after recovery: %v / %v", names(local), names(cloud))
	}
}

func (w *winRclone) version() string {
	out, _ := w.run("version")
	line, _, _ := strings.Cut(out, "\n")
	return strings.TrimSpace(strings.TrimPrefix(line, "rclone "))
}

// The job object must end rclone when the daemon is killed.
func TestWindowsChildDiesWithParent(t *testing.T) {
	w := newWinRclone(t)
	w.write(filepath.Join(w.local, "slow.bin"), strings.Repeat("x", 10<<20))
	parent := exec.Command(os.Args[0])
	parent.Env = append(os.Environ(), "CF_PDEATHSIG_PARENT=parent", "CF_RCLONE="+w.exe,
		"CF_CONFIG="+w.cfg, "CF_SRC="+w.local, "CF_DST="+w.cloud)
	out, err := parent.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = parent.Process.Kill(); _ = parent.Wait() })
	line, _ := bufio.NewReader(out).ReadString('\n')
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatalf("helper said %q", line)
	}
	child, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	// Our own rclone, cleanup only.
	t.Cleanup(func() { _ = windows.TerminateProcess(child, 1); _ = windows.CloseHandle(child) })
	waitFor(t, "rclone to copy", func() bool { return len(matches(t, w.cloud, "*.partial")) > 0 })
	if ev, _ := windows.WaitForSingleObject(child, 0); ev != uint32(windows.WAIT_TIMEOUT) {
		t.Fatal("child not running before the kill")
	}
	if err := parent.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if ev, err := windows.WaitForSingleObject(child, 5000); ev != windows.WAIT_OBJECT_0 {
		t.Fatalf("rclone still runs 5 s after its parent was killed (%#x %v)", ev, err)
	}
	t.Logf("rclone ended %v after its parent", time.Since(start))
}

// A daemon without a console (DETACHED_PROCESS) or with one without a window
// (CREATE_NO_WINDOW) starts a child without a window and can still stop it.
func TestWindowsNoConsoleWindow(t *testing.T) {
	run := func(t *testing.T, flags uint32, env ...string) (rep consoleReport) {
		t.Helper()
		ready := filepath.Join(t.TempDir(), "ready")
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), append(env, "CF_PDEATHSIG_PARENT=console", "CF_READY="+ready)...)
		cmd.SysProcAttr = &windows.SysProcAttr{CreationFlags: flags}
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("helper: %v %q", err, out)
		}
		if err := json.Unmarshal(out, &rep); err != nil {
			t.Fatalf("helper said %q", out)
		}
		t.Logf("%+v", rep)
		return rep
	}
	// The controls: these checks do see a window.
	t.Run("control", func(t *testing.T) {
		if rep := run(t, windows.CREATE_NEW_CONSOLE); !rep.ConsoleVisible {
			t.Fatal("a new console is not seen as visible here, so the other cases prove nothing")
		}
	})
	t.Run("control, a new window", func(t *testing.T) {
		if rep := run(t, windows.CREATE_NO_WINDOW, "CF_CHILD_NEW_CONSOLE=1"); len(rep.Windows) == 0 {
			t.Fatal("a window that appears is not seen here, so the other cases prove nothing")
		}
	})
	for name, flags := range map[string]uint32{"detached": windows.DETACHED_PROCESS, "no window": windows.CREATE_NO_WINDOW} {
		t.Run(name, func(t *testing.T) {
			rep := run(t, flags)
			if rep.Error != "" || rep.ConsoleVisible || len(rep.Windows) != 0 {
				t.Fatalf("visible window or error: %+v", rep)
			}
			if rep.Exit != 7 {
				t.Fatalf("child exit %d, want 7: Ctrl+Break did not reach it", rep.Exit)
			}
		})
	}
}

// defaultLog collects what the default logger writes during a test.
func defaultLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	out, flags := log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() {
		slog.SetDefault(old)
		log.SetOutput(out) // SetDefault redirected the log package too
		log.SetFlags(flags)
	})
	return &buf
}

// A child on another console cannot get Ctrl+Break: it is killed, so that it
// ends, and the log says that it was.
func TestWindowsTerminateOtherConsole(t *testing.T) {
	ready := filepath.Join(t.TempDir(), "ready")
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "CF_PDEATHSIG_PARENT=wait", "CF_READY="+ready)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE}
	if err := startChild(cmd); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
	waitFor(t, "the child", func() bool { _, err := os.Stat(ready); return err == nil })

	logged := defaultLog(t)
	if err := terminate(cmd.Process); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the child still runs")
	}
	if code := cmd.ProcessState.ExitCode(); code == 7 {
		t.Errorf("exit %d: the child got Ctrl+Break, so this test proves nothing", code)
	}
	if !strings.Contains(logged.String(), "Ctrl+Break") {
		t.Errorf("the hard stop is not logged: %q", logged.String())
	}
}

// Windows answers for an event sent to a group that has only just ended without
// sending it to anybody else, so terminate asks who is on the console.
func TestWindowsCtrlBreakToAnEndedGroup(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "CF_PDEATHSIG_PARENT=ended")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := cmd.Output()
	t.Logf("%s", out)
	if err != nil || strings.Count(string(out), "reached this process false") != 2 {
		t.Errorf("an event sent to an ended group reached this process (%v): correct the comment in terminate", err)
	}
}

// A lock stays when its process is the rclone that CloudFerry runs, whatever
// that program is called.
func TestWindowsConfiguredRcloneLockStays(t *testing.T) {
	dir := t.TempDir()
	cmd := running(t, "engine")
	lock := writeLock(t, dir, "a..b.lck", fmt.Sprintf(`{"PID":"%d"}`, cmd.Process.Pid))
	upper := strings.ToUpper(cmd.Path)
	for _, configured := range []string{cmd.Path, upper} {
		if removed, err := (&Runner{RclonePath: configured}).ClearStaleLock(dir); removed || err != nil {
			t.Fatalf("configured %s: removed=%v err=%v", configured, removed, err)
		}
	}
	// The control: with another program configured, the lock is stale.
	if removed, err := (&Runner{RclonePath: `C:\tools\rclone.exe`}).ClearStaleLock(dir); !removed || err != nil {
		t.Fatalf("control: removed=%v err=%v, %s", removed, err, lock)
	}
}

// A child that already ended must not turn terminate into a Ctrl+Break for the
// whole console, this process included.
func TestWindowsTerminateEndedChild(t *testing.T) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt)
	defer signal.Stop(ch)
	cmd := exec.Command("cmd", "/c", "exit 0")
	if err := startChild(cmd); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "cmd to end", func() bool { return !processRuns(t, cmd.Process.Pid) })
	logged := defaultLog(t)
	_ = terminate(cmd.Process) // the runner ignores the error
	_ = cmd.Wait()
	select {
	case <-ch:
		t.Fatal("this process got the Ctrl+Break")
	case <-time.After(time.Second):
	}
	if logged.Len() != 0 { // nothing was stopped the hard way
		t.Errorf("logged: %q", logged.String())
	}
}

func processRuns(t *testing.T, pid int) bool {
	t.Helper()
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	ev, err := windows.WaitForSingleObject(h, 0)
	return err == nil && ev == uint32(windows.WAIT_TIMEOUT)
}

// A lock is removed only if its process is gone or is not rclone. A running
// rclone is covered by TestWindowsGentleStop.
func TestWindowsStaleLock(t *testing.T) {
	gone := exec.Command("cmd", "/c", "exit 0")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	other := exec.Command("ping", "-n", "30", "127.0.0.1")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Process.Kill(); _ = other.Wait() })

	if pidAlive(gone.Process.Pid) || !pidAlive(other.Process.Pid) || !pidAlive(os.Getpid()) {
		t.Error("pidAlive is wrong")
	}
	if !pidAlive(4) { // the System process: access is denied
		t.Error("a process that cannot be opened must count as alive")
	}
	if path, ok := pidCmdline(other.Process.Pid, ""); !ok || !strings.EqualFold(filepath.Base(path), "ping.exe") {
		t.Errorf("pidCmdline(ping) = %q, %v", path, ok)
	}
	// This test binary is rclonecmd.test.exe: its name holds "rclone".
	if path, ok := pidCmdline(os.Getpid(), ""); ok {
		t.Errorf("pidCmdline of a program named like rclone = %q, want not ok", path)
	}
	for name, pid := range map[string]int{"gone": gone.Process.Pid, "not rclone": other.Process.Pid} {
		dir := t.TempDir()
		lock := filepath.Join(dir, "a..b.lck")
		if err := os.WriteFile(lock, fmt.Appendf(nil, `{"PID":"%d"}`, pid), 0o600); err != nil {
			t.Fatal(err)
		}
		if removed, err := (&Runner{}).ClearStaleLock(dir); !removed || err != nil {
			t.Errorf("%s: removed=%v err=%v", name, removed, err)
		}
	}
}

// Records what bisync does when the cloud holds two names that differ only in
// capitals, which Windows takes for one (docs/spikes/windows.md). The cloud
// stays as it is, no version is lost and no run reports success. It is not
// enough for the spec: beside a synced file the other one first replaces it on
// this computer, so the cloud has to be checked before bisync runs.
func TestWindowsCaseOnlyNames(t *testing.T) {
	t.Run("both new", func(t *testing.T) {
		caseOnlyNames(t, false, engine.DuplicateNames, engine.DuplicateNames)
	})
	t.Run("one synced before", func(t *testing.T) {
		caseOnlyNames(t, true, engine.NeedsRelink, engine.DuplicateNames)
	})
}

// caseOnlyNames expects the outcome firstRun from the run that meets the second
// name, and laterRuns from the runs the user may still ask for.
func caseOnlyNames(t *testing.T, syncedFirst bool, firstRun, laterRuns engine.Outcome) {
	w := newWinRclone(t)
	if out, err := exec.Command("fsutil", "file", "setCaseSensitiveInfo", w.cloud, "enable").CombinedOutput(); err != nil {
		t.Fatalf("cannot make the cloud folder case sensitive: %v: %s", err, out)
	}
	w.link(w.cloud, w.local, w.cloud)

	sync := func(step string) engine.Outcome {
		out, code := w.run(w.args(w.cloud)...)
		st := newLogState(nil)
		st.cloudFolder = anyCloudFolder
		for _, line := range strings.Split(out, "\n") {
			st.add(line)
		}
		outcome, msg := classify(code, false, st)
		t.Logf("%s: exit %d, outcome %v, %q", step, code, outcome, msg)
		t.Logf("%s: local %v, cloud %v, trash %v", step, tree(t, w.local), tree(t, w.cloud), tree(t, w.trash))
		return outcome
	}
	// Other files, so that one delete is below the delete guard (DeleteFloor).
	for i := range 8 {
		w.write(filepath.Join(w.cloud, fmt.Sprintf("other%d.txt", i)), "x")
	}
	w.write(filepath.Join(w.cloud, "a.txt"), "lower")
	if syncedFirst {
		if outcome := sync("first"); outcome != engine.OK {
			t.Fatalf("outcome with one name = %v", outcome)
		}
	}
	w.write(filepath.Join(w.cloud, "A.txt"), "UPPER!")

	for i, want := range []engine.Outcome{firstRun, laterRuns, laterRuns} {
		step := fmt.Sprintf("run %d", i+1)
		if outcome := sync(step); outcome != want {
			t.Errorf("%s: outcome %v, want %v", step, outcome, want)
		}
		if c := tree(t, w.cloud); c["a.txt"] != "lower" || c["A.txt"] != "UPPER!" {
			t.Errorf("%s changed the cloud: %v", step, c)
		}
		// The version this computer had is still here or in the trash.
		if syncedFirst && !holds(tree(t, w.local), "lower") && !holds(tree(t, w.trash), "lower") {
			t.Errorf("%s: the synced version is gone", step)
		}
	}
}

func holds(files map[string]string, content string) bool {
	return slices.Contains(slices.Collect(maps.Values(files)), content)
}
