package rclonecmd

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/testutil"
)

// The test binary doubles as a fake rclone: started as "rclone" (or as "other",
// a program of another name, or "engine") it plays scenario.json next to it.

type scenario struct {
	Lines      []string // written to stderr, one per line
	Stdout     string   // written to stdout
	BigLine    int      // if >0, a single stderr line of this many bytes
	Exit       int
	SleepMs    int  // sleep after printing (waits for a signal)
	IgnoreTerm bool // ignore SIGTERM while sleeping
	TermExit   int  // if >0, exit with this code on SIGTERM
	DumpTo     string
	ReadyFile  string
	TrashFile  bool              // put a file into the folder of --backup-dir1
	CallsLog   string            // append the arguments of each call to this file
	Listings   map[string]string // stdout for the call with these arguments
	Failures   []string          // calls that fail with "permission denied"
	Names      string            // the listing of the names before a run on Windows; "" lists nothing
	NamesPlay  bool              // that listing plays the scenario like any other call
	Folds      bool              // what rclone says about the cloud and capitals
}

// pdeathsigParent is the helper process body (set by a platform test file).
var pdeathsigParent func()

func TestMain(m *testing.M) {
	if testutil.ProgramName() == "late" {
		runLate(filepath.Join(filepath.Dir(os.Args[0]), "late.txt"))
		return
	}
	if testutil.ProgramName() == "renaming" {
		runRenaming(filepath.Join(filepath.Dir(os.Args[0]), "renaming.json"))
		return
	}
	if n := testutil.ProgramName(); n == "rclone" || n == "other" || n == "engine" {
		runFake(filepath.Join(filepath.Dir(os.Args[0]), "scenario.json"))
		return
	}
	if os.Getenv("CF_PDEATHSIG_PARENT") != "" && pdeathsigParent != nil {
		pdeathsigParent()
		return
	}
	os.Exit(m.Run())
}

// renaming is what the program "renaming" does before it runs Rclone: when it
// is asked for the listing of the folder Listed, From becomes To.
type renaming struct{ Rclone, Listed, From, To, Content string }

func runRenaming(file string) {
	var c renaming
	b, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	args := os.Args[1:]
	if err == nil && slices.Contains(args, "--resync") && c.Listed == "" {
		if err = os.WriteFile(c.From, []byte(c.Content), 0o600); err == nil {
			err = os.Rename(c.From, c.To)
		}
	}
	if err == nil && slices.Contains(args, "lsjson") && args[len(args)-1] == c.Listed {
		err = os.Rename(c.From, c.To)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "renaming:", err)
		os.Exit(99)
	}
	passOn(c.Rclone)
}

// runLate runs the rclone that file names in its own place: a stop that kills
// this program leaves that rclone running to its end, as when it comes too late.
func runLate(file string) {
	bin, err := os.ReadFile(file)
	if err != nil {
		fmt.Fprintln(os.Stderr, "late:", err)
		os.Exit(99)
	}
	passOn(string(bin))
}

// passOn runs rclone with the arguments of this program and ends as it ends.
func passOn(rclone string) {
	cmd := exec.Command(rclone, os.Args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		os.Exit(exit.ExitCode())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "passing on:", err)
		os.Exit(99)
	}
	os.Exit(0)
}

func runFake(file string) {
	var sc scenario
	b, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(b, &sc)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "fake:", err)
		os.Exit(99)
	}
	// A run on Windows first lists the names in the cloud.
	args := os.Args[1:]
	if len(args) > 1 && args[0] == "--config" {
		args = args[2:]
	}
	if !sc.NamesPlay && len(args) > 0 && args[0] == "lsjson" && slices.Contains(args, "--use-json-log") {
		fmt.Println(cmp.Or(sc.Names, "[]"))
		return
	}
	if len(args) > 1 && args[0] == "backend" && args[1] == "features" && slices.Contains(args, "--use-json-log") {
		fmt.Printf(`{"Features":{"CaseInsensitive":%v}}`, sc.Folds)
		return
	}
	if sc.DumpTo != "" {
		d, _ := json.Marshal(map[string]any{"args": os.Args[1:], "env": os.Environ()})
		os.WriteFile(sc.DumpTo, d, 0o600)
	}
	// Ctrl+Break arrives as os.Interrupt on Windows.
	stop := os.Signal(syscall.SIGTERM)
	if runtime.GOOS == "windows" {
		stop = os.Interrupt
	}
	termCh := make(chan os.Signal, 1)
	if sc.IgnoreTerm || sc.TermExit > 0 {
		signal.Notify(termCh, stop)
	}
	if sc.IgnoreTerm {
		termCh = nil // taken and never read
	}
	call := strings.Join(os.Args[1:], " ")
	if sc.CallsLog != "" {
		f, err := os.OpenFile(sc.CallsLog, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
		if err != nil {
			os.Exit(99)
		}
		fmt.Fprintln(f, call)
		f.Close()
	}
	if slices.Contains(sc.Failures, call) {
		fmt.Fprintln(os.Stderr, "permission denied")
		os.Exit(1)
	}
	fmt.Fprint(os.Stdout, sc.Listings[call])
	if i := slices.Index(os.Args, "--backup-dir1"); sc.TrashFile && i > 0 {
		os.WriteFile(filepath.Join(os.Args[i+1], "f"), []byte("x"), 0o600)
	}
	if sc.Stdout != "" {
		fmt.Fprint(os.Stdout, sc.Stdout)
	}
	for _, l := range sc.Lines {
		fmt.Fprintln(os.Stderr, l)
	}
	if sc.BigLine > 0 {
		fmt.Fprintln(os.Stderr, `{"level":"info","msg":"`+strings.Repeat("x", sc.BigLine)+`"}`)
	}
	if sc.ReadyFile != "" {
		os.WriteFile(sc.ReadyFile, []byte("1"), 0o600)
	}
	if sc.SleepMs > 0 {
		select {
		case <-termCh:
			os.Exit(sc.TermExit)
		case <-time.After(time.Duration(sc.SleepMs) * time.Millisecond):
		}
	}
	os.Exit(sc.Exit)
}

type fakeEnv struct {
	t       *testing.T
	runner  *Runner
	req     engine.Request
	dump    string
	ready   string
	trashRt string
}

// newFake builds a Runner pointing at a fake rclone that plays scenario sc.
func newFake(t *testing.T, sc scenario) *fakeEnv {
	t.Helper()
	dir := t.TempDir()
	e := &fakeEnv{t: t, dump: filepath.Join(dir, "dump.json"), ready: filepath.Join(dir, "ready")}
	sc.DumpTo, sc.ReadyFile = e.dump, e.ready
	wrapper := fakeProgram(t, dir, "rclone", sc)
	local := filepath.Join(dir, "local")
	os.Mkdir(local, 0o700)
	filters := filepath.Join(dir, "filters.txt")
	os.WriteFile(filters, []byte("- *.tmp\n"), 0o600)
	e.trashRt = filepath.Join(dir, "trash")
	e.runner = &Runner{RclonePath: wrapper, StopTimeout: 2 * time.Second}
	e.req = engine.Request{Local: local, Dest: filepath.Join(dir, "remote"), WorkDir: filepath.Join(dir, "wd"),
		TrashRoot: e.trashRt, FiltersFile: filters, MaxDeletePercent: 25}
	return e
}

// fakeProgram puts a fake of this name into dir and returns its path.
func fakeProgram(t *testing.T, dir, name string, sc scenario) string {
	t.Helper()
	b, err := json.Marshal(sc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenario.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	return testutil.SelfAs(t, dir, name)
}

func (e *fakeEnv) sync(ctx context.Context) engine.Result {
	e.t.Helper()
	res, err := e.runner.Sync(ctx, e.req)
	if err != nil {
		e.t.Fatalf("Sync: %v", err)
	}
	return res
}

func (e *fakeEnv) dumped() (args, env []string) {
	e.t.Helper()
	b, err := os.ReadFile(e.dump)
	if err != nil {
		e.t.Fatal(err)
	}
	var d struct{ Args, Env []string }
	if err := json.Unmarshal(b, &d); err != nil {
		e.t.Fatal(err)
	}
	return d.Args, d.Env
}

func (e *fakeEnv) waitReady() {
	e.t.Helper()
	for i := 0; i < 500; i++ {
		if _, err := os.Stat(e.ready); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("fake rclone never became ready")
}
