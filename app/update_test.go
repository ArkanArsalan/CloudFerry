package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/app/internal/bridge"
	"github.com/ArkanArsalan/CloudFerry/app/internal/update"
)

func TestCurrentVersion(t *testing.T) {
	var ran []string
	answer := func(out string, code int, err error) update.Runner {
		return func(_ context.Context, name string, args ...string) (string, int, error) {
			ran = append(ran, strings.Join(append([]string{name}, args...), " "))
			return out, code, err
		}
	}
	app := filepath.Join("/opt/x", "cloudferry-app")
	for name, c := range map[string]struct {
		run  update.Runner
		app  string
		want string
	}{
		"printed":    {answer("cloudferry v1.2.0\n", 0, nil), app, "v1.2.0"},
		"no program": {answer("", -1, errors.New("not found")), app, ""},
		"failed":     {answer("cloudferry 1.2.0", 1, nil), app, ""},
		"silent":     {answer("", 0, nil), app, ""},
		"no path":    {answer("cloudferry 1.2.0", 0, nil), "", ""},
	} {
		if got := currentVersion(context.Background(), c.run, c.app); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if len(ran) == 0 || ran[0] != filepath.Join("/opt/x", "cloudferry")+" version" {
		t.Errorf("ran %q", ran)
	}
}

func TestResolved(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	link := filepath.Join(dir, "link")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	if got := resolved(link); got != want {
		t.Errorf("resolved(link) = %q, want %q", got, want)
	}
	gone := filepath.Join(dir, "gone")
	if got := resolved(gone); got != gone {
		t.Errorf("resolved(gone) = %q", got)
	}
	if got := resolved(""); got != "" {
		t.Errorf("resolved(\"\") = %q", got)
	}
}

func TestCacheDir(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	if got, want := updateCacheDir(), filepath.Join(cache, "cloudferry-app", "update"); got != want {
		t.Errorf("updateCacheDir = %q, want %q", got, want)
	}
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("HOME", "")
	if got := updateCacheDir(); got != "" {
		t.Errorf("updateCacheDir without a home = %q", got)
	}
}

// Before the background detection is done the state is idle, a check waits for
// it, and nothing else does anything.
func TestLaterUpdates(t *testing.T) {
	l := newLaterUpdates()
	if s := l.State(); s != (update.State{Phase: update.PhaseIdle}) {
		t.Errorf("State = %+v", s)
	}
	if err := l.Start(); err == nil {
		t.Error("Start worked")
	}
	l.Now()
	l.Cancel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := l.Check(ctx); err == nil {
		t.Error("Check worked without an updater")
	}

	checked := make(chan update.State, 1)
	go func() {
		s, _ := l.Check(context.Background())
		checked <- s
	}()
	select {
	case s := <-checked:
		t.Fatalf("Check did not wait: %+v", s)
	case <-time.After(20 * time.Millisecond):
	}
	f := newFakeUpdates(func(update.State) {}, func() {}, false)
	l.set(f)
	select {
	case s := <-checked:
		if s.Phase != update.PhaseAvailable || s.Version != "9.9.9" {
			t.Errorf("Check = %+v", s)
		}
	case <-time.After(time.Second):
		t.Fatal("Check did not return")
	}
	if l.State().Current != "1.0.0" {
		t.Errorf("State = %+v", l.State())
	}
}

// states records what the fake reports.
type states struct {
	mu  sync.Mutex
	got []update.State
}

func (s *states) add(st update.State) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, st)
}

func (s *states) phases() []update.Phase {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []update.Phase
	for _, st := range s.got {
		if len(out) == 0 || out[len(out)-1] != st.Phase {
			out = append(out, st.Phase)
		}
	}
	return out
}

func waitPhase(t *testing.T, u interface{ State() update.State }, p update.Phase) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); u.State().Phase != p; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("phase %q not reached, state %+v", p, u.State())
		}
	}
}

func TestFakeUpdates(t *testing.T) {
	var s states
	var updated atomic.Int32
	f := newFakeUpdates(s.add, func() { updated.Add(1) }, false)
	f.step = time.Millisecond
	first := f.State()
	if first.Current != "1.0.0" || first.Version != "9.9.9" || first.Phase != update.PhaseAvailable ||
		first.PageURL != "https://github.com/ArkanArsalan/CloudFerry/releases" {
		t.Fatalf("State = %+v", first)
	}
	for range 2 { // it can be played again
		if err := f.Start(); err != nil {
			t.Fatal(err)
		}
		if err := f.Start(); err == nil {
			t.Error("a second Start worked")
		}
		waitPhase(t, f, update.PhaseIdle)
		if st := f.State(); st.Current != "9.9.9" || st.Version != "" || st.PageURL != "" || st.Error != "" {
			t.Errorf("after the update: %+v", st)
		}
		if err := f.Start(); err == nil {
			t.Error("Start worked after the update")
		}
		if st, err := f.Check(context.Background()); err != nil || st.Phase != update.PhaseAvailable ||
			st.Current != "1.0.0" || st.Version != "9.9.9" || st.PageURL != first.PageURL {
			t.Errorf("Check = %+v, %v", st, err)
		}
	}
	for end := time.Now().Add(time.Second); updated.Load() != 2 && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	if n := updated.Load(); n != 2 {
		t.Errorf("updated %d times", n)
	}
	want := []update.Phase{update.PhaseDownloading, update.PhaseWaiting, update.PhaseInstalling, update.PhaseRestarting,
		update.PhaseIdle, update.PhaseAvailable}
	if got := s.phases(); !slices.Equal(got, append(slices.Clone(want), want...)) {
		t.Errorf("phases = %v", got)
	}
}

// sentEvents records what the app sends to the window.
type sentEvents struct {
	mu  sync.Mutex
	got []any
}

func (e *sentEvents) Emit(_ string, data any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.got = append(e.got, data)
}

// The window gets the new state first, then the view "updated".
func TestDevCopyUpdateEndsLikeARealOne(t *testing.T) {
	t.Setenv("CLOUDFERRY_APP_DEV", "1")
	t.Setenv("CLOUDFERRY_APP_DEV_UPDATE", "")
	em := &sentEvents{}
	later := newLaterUpdates()
	followUpdates(context.Background(), later, nil, em, "", func(string) { t.Error("restarted") })
	f, ok := later.u.(*fakeUpdates)
	if !ok {
		t.Fatalf("got %T", later.u)
	}
	f.step = time.Millisecond
	if err := f.Start(); err != nil {
		t.Fatal(err)
	}
	last := func() (before, at any) {
		em.mu.Lock()
		defer em.mu.Unlock()
		if len(em.got) < 2 {
			return nil, nil
		}
		return em.got[len(em.got)-2], em.got[len(em.got)-1]
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		before, at := last()
		if at == (Launch{View: "updated"}) {
			if s, ok := before.(update.State); !ok || s.Phase != update.PhaseIdle || s.Current != "9.9.9" {
				t.Errorf("sent before the view: %+v", before)
			}
			return
		}
		if time.Now().After(end) {
			t.Fatalf("no view \"updated\", last %+v", at)
		}
	}
}

func TestFakeUpdatesFail(t *testing.T) {
	f := newFakeUpdates(func(update.State) {}, func() {}, true)
	f.step = time.Millisecond
	for range 2 { // "Try again" works
		if err := f.Start(); err != nil {
			t.Fatal(err)
		}
		waitPhase(t, f, update.PhaseFailed)
		if st := f.State(); st.Error == "" {
			t.Errorf("State = %+v", st)
		}
	}
	if st, _ := f.Check(context.Background()); st.Phase != update.PhaseFailed || st.CheckedAt == nil {
		t.Errorf("Check = %+v", st)
	}
}

func TestFakeUpdatesCancelAndNow(t *testing.T) {
	f := newFakeUpdates(func(update.State) {}, func() {}, false)
	f.step = time.Hour
	if err := f.Start(); err != nil {
		t.Fatal(err)
	}
	f.Cancel()
	waitPhase(t, f, update.PhaseAvailable)

	f.step = 50 * time.Millisecond
	if err := f.Start(); err != nil {
		t.Fatal(err)
	}
	waitPhase(t, f, update.PhaseWaiting)
	f.Now()
	waitPhase(t, f, update.PhaseInstalling)
	f.Cancel() // too late
	waitPhase(t, f, update.PhaseIdle)
}

// stubUpdates has a fixed state; Cancel moves it to after.
type stubUpdates struct {
	mu           sync.Mutex
	phase, after update.Phase
}

func (s *stubUpdates) State() update.State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return update.State{Phase: s.phase}
}

func (s *stubUpdates) Cancel() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.after != "" {
		s.phase = s.after
	}
}

func (s *stubUpdates) Check(context.Context) (update.State, error) { return s.State(), nil }
func (s *stubUpdates) Start() error                                { return nil }
func (s *stubUpdates) Now()                                        {}

func TestQuit(t *testing.T) {
	for name, c := range map[string]struct {
		phase, after update.Phase
		quits        bool
	}{
		"idle":        {update.PhaseIdle, "", true},
		"available":   {update.PhaseAvailable, "", true},
		"failed":      {update.PhaseFailed, "", true},
		"installed":   {update.PhaseInstalled, "", true},
		"downloading": {update.PhaseDownloading, update.PhaseAvailable, true},
		"waiting":     {update.PhaseWaiting, update.PhaseAvailable, true},
		// The download folder is not removed in time: quit anyway.
		"slow cancel": {update.PhaseDownloading, "", true},
		// Cancel came too late.
		"too late":   {update.PhaseWaiting, update.PhaseInstalling, false},
		"installing": {update.PhaseInstalling, "", false},
		"restarting": {update.PhaseRestarting, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			var quit, shown bool
			quitUnlessInstalling(&stubUpdates{phase: c.phase, after: c.after},
				func() { shown = true }, func() { quit = true })
			if quit != c.quits || shown == c.quits {
				t.Errorf("quit = %v, shown = %v", quit, shown)
			}
		})
	}
}

func TestUpdateItem(t *testing.T) {
	for phase, visible := range map[update.Phase]bool{
		update.PhaseIdle: false, update.PhaseAvailable: true, update.PhaseFailed: true,
		update.PhaseDownloading: false, update.PhaseWaiting: false, update.PhaseInstalling: false,
		update.PhaseRestarting: false, update.PhaseInstalled: false,
	} {
		label, got := updateItem(update.State{Phase: phase, Version: "1.2.0"})
		if got != visible || label != "Update to 1.2.0…" {
			t.Errorf("%s: %q, %v", phase, label, got)
		}
	}
}

func TestRestartArgs(t *testing.T) {
	var path string
	var argv, env []string
	err := restart("/usr/bin/cloudferry-app", func(p string, a, e []string) error {
		path, argv, env = p, a, e
		return nil
	}, func(*exec.Cmd) error {
		t.Error("started a second process")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if path != "/usr/bin/cloudferry-app" || !slices.Equal(argv, []string{"cloudferry-app", "--view=updated"}) || len(env) == 0 {
		t.Errorf("exec %q %q (%d env)", path, argv, len(env))
	}
	if background(argv) || parseLaunch(argv).View != "updated" || !showSecond(argv) {
		t.Errorf("the new start of %q does not show the window", argv)
	}
}

func TestRestartAfterExecFailed(t *testing.T) {
	execve := func(string, []string, []string) error { return errors.New("exec failed") }
	var started []*exec.Cmd
	var result error
	start := func(c *exec.Cmd) error {
		started = append(started, c)
		return result
	}
	if err := restart("/usr/bin/cloudferry-app", execve, start); err != nil {
		t.Fatal(err)
	}
	if len(started) != 1 {
		t.Fatalf("started %d times", len(started))
	}
	c := started[0]
	if c.Path != "/usr/bin/cloudferry-app" || !slices.Equal(c.Args, []string{"cloudferry-app", "--view=updated"}) {
		t.Errorf("started %q %q", c.Path, c.Args)
	}
	if c.SysProcAttr == nil || !c.SysProcAttr.Setsid || c.Stdin != nil || c.Stdout != nil || c.Stderr != nil || c.Env != nil {
		t.Errorf("attr %+v, or it has pipes or another environment", c.SysProcAttr)
	}
	result = errors.New("no such file")
	if err := restart("/usr/bin/cloudferry-app", execve, start); !errors.Is(err, result) {
		t.Errorf("err = %v", err)
	}
}

// A development copy must never look up or contact anything.
func TestDevCopyGetsTheFake(t *testing.T) {
	var made int
	newReal := func() follower {
		made++
		return newFakeUpdates(func(update.State) {}, func() {}, false)
	}
	t.Setenv("CLOUDFERRY_APP_DEV", "1")
	t.Setenv("CLOUDFERRY_APP_DEV_UPDATE", "")
	u := updaterFor(newReal, func(update.State) {}, func() {})
	if f, ok := u.(*fakeUpdates); !ok || f.fail || made != 0 {
		t.Errorf("got %T, the real updater was made %d times", u, made)
	}
	t.Setenv("CLOUDFERRY_APP_DEV_UPDATE", "fail")
	if f, ok := updaterFor(newReal, func(update.State) {}, func() {}).(*fakeUpdates); !ok || !f.fail || made != 0 {
		t.Errorf("no failing fake, the real updater was made %d times", made)
	}
	t.Setenv("CLOUDFERRY_APP_DEV", "")
	updaterFor(newReal, func(update.State) {}, func() {})
	if made != 1 {
		t.Errorf("the installed app made the real updater %d times", made)
	}
}

// Changes arrive from several goroutines: the tray must end with the newest
// one, apply one at a time, and hold no lock while it calls Wails.
func TestTrayAppliesInOrder(t *testing.T) {
	var inside atomic.Int32
	var mu sync.Mutex
	var last trayView
	var tr *tray
	tr = &tray{paused: map[string]bool{}, needs: map[string]bool{}, shown: trayView{toggle: "Pause all", tip: appName()}}
	tr.show = func(old, next trayView) {
		if inside.Add(1) != 1 {
			t.Error("two changes are applied at once")
		}
		defer inside.Add(-1)
		tr.mu.Lock() // the click handler of "Pause all" takes it
		tr.mu.Unlock()
		if next.update == "Update to 0…" {
			tr.observe("", update.State{Phase: update.PhaseAvailable, Version: "1"}) // a call from inside must not block
		}
		time.Sleep(time.Millisecond)
		mu.Lock()
		last = next
		mu.Unlock()
	}
	tr.observe("", update.State{Phase: update.PhaseAvailable, Version: "0"})
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			tr.observe("", update.State{Phase: update.PhaseAvailable, Version: strconv.Itoa(i)})
			tr.observe("", bridge.DaemonState{Up: i%2 == 0})
		})
	}
	wg.Wait()
	tr.observe("", bridge.DaemonState{Up: false})
	tr.observe("", update.State{Phase: update.PhaseFailed, Version: "2.0.0"})
	mu.Lock()
	defer mu.Unlock()
	want := trayView{toggle: "Pause all", tip: appName() + ": not running", update: "Update to 2.0.0…"}
	if last != want {
		t.Errorf("shown %+v, want %+v", last, want)
	}
}
