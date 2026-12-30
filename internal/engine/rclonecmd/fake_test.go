package rclonecmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// The test binary doubles as a fake rclone: a wrapper script sets
// CF_FAKE_SCENARIO to a JSON file and re-executes the test binary.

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
}

// pdeathsigParent is the helper process body (set by a platform test file).
var pdeathsigParent func()

func TestMain(m *testing.M) {
	if f := os.Getenv("CF_FAKE_SCENARIO"); f != "" {
		runFake(f)
		return
	}
	if os.Getenv("CF_PDEATHSIG_PARENT") != "" && pdeathsigParent != nil {
		pdeathsigParent()
		return
	}
	os.Exit(m.Run())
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
	if sc.DumpTo != "" {
		d, _ := json.Marshal(map[string]any{"args": os.Args[1:], "env": os.Environ()})
		os.WriteFile(sc.DumpTo, d, 0o600)
	}
	termCh := make(chan os.Signal, 1)
	if sc.IgnoreTerm {
		signal.Ignore(syscall.SIGTERM)
	} else if sc.TermExit > 0 {
		signal.Notify(termCh, syscall.SIGTERM)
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
	scen    string
	dump    string
	ready   string
	trashRt string
}

// newFake builds a Runner pointing at a wrapper script for scenario sc.
func newFake(t *testing.T, sc scenario) *fakeEnv {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake rclone uses a shell wrapper")
	}
	dir := t.TempDir()
	e := &fakeEnv{t: t, dump: filepath.Join(dir, "dump.json"), ready: filepath.Join(dir, "ready")}
	sc.DumpTo, sc.ReadyFile = e.dump, e.ready
	e.scen = filepath.Join(dir, "scenario.json")
	b, _ := json.Marshal(sc)
	if err := os.WriteFile(e.scen, b, 0o600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(dir, "rclone")
	script := fmt.Sprintf("#!/bin/sh\nCF_FAKE_SCENARIO='%s' exec '%s' \"$@\"\n", e.scen, exe)
	if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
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
