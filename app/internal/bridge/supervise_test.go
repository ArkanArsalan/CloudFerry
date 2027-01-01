package bridge

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeProcess ends with the code that is sent to it.
type fakeProcess chan int

func (d fakeProcess) Wait() int { return <-d }

func ended(code int) fakeProcess {
	d := make(fakeProcess, 1)
	d <- code
	return d
}

// world is what a supervisor sees. Each start takes the next of starts.
type world struct {
	t       *testing.T
	starts  []fakeProcess
	started int
	found   []fakeProcess // taken by Find before anything is started
	reports []string
	now     time.Time
	step    time.Duration // the time each start takes
	busy    int           // how often Installing still says yes
}

func (w *world) supervisor() *Supervisor {
	return &Supervisor{
		Find: func() (Daemon, bool) {
			if len(w.found) == 0 {
				return nil, false
			}
			d := w.found[0]
			w.found = w.found[1:]
			return d, true
		},
		Start: func() (Daemon, error) {
			if w.started == len(w.starts) {
				w.t.Fatalf("one start too many: %d", w.started+1)
			}
			w.started++
			w.now = w.now.Add(w.step)
			return w.starts[w.started-1], nil
		},
		Installing: func() bool {
			if w.busy > 0 {
				w.busy--
				return true
			}
			return false
		},
		Report: func(m string) { w.reports = append(w.reports, m) },
		now:    func() time.Time { return w.now },
		poll:   time.Millisecond,
		retry:  time.Millisecond,
	}
}

// run runs the supervisor until it gives up on its own.
func (w *world) run() {
	w.t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); w.supervisor().Run(context.Background()) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		w.t.Fatal("the supervisor did not return")
	}
}

func crashes(n int) []fakeProcess {
	var l []fakeProcess
	for range n {
		l = append(l, ended(1))
	}
	return l
}

func TestSupervisorRestartsThreeTimesInTenMinutes(t *testing.T) {
	w := &world{t: t, starts: crashes(4), step: time.Minute}
	w.run()
	if w.started != 4 {
		t.Errorf("%d starts, want the first one and 3 restarts", w.started)
	}
	if len(w.reports) != 1 || !strings.Contains(w.reports[0], "Syncing is not running") {
		t.Errorf("reports = %q", w.reports)
	}
}

// Old restarts no longer count: one every 4 minutes is never more than 3 in 10.
func TestSupervisorForgetsOldRestarts(t *testing.T) {
	w := &world{t: t, starts: append(crashes(8), ended(0)), step: 4 * time.Minute}
	w.run()
	if w.started != 9 || len(w.reports) != 0 {
		t.Errorf("%d starts, reports %q", w.started, w.reports)
	}
}

func TestSupervisorLeavesAStoppedDaemonStopped(t *testing.T) {
	for name, w := range map[string]*world{
		"its own":       {starts: []fakeProcess{ended(0)}},
		"found running": {found: []fakeProcess{ended(0)}},
	} {
		w.t = t
		w.run()
		if w.started != len(w.starts) || len(w.reports) != 0 {
			t.Errorf("%s: %d starts, reports %q", name, w.started, w.reports)
		}
	}
}

func TestSupervisorStartsAFoundDaemonAgainAfterACrash(t *testing.T) {
	w := &world{t: t, found: []fakeProcess{ended(1)}, starts: []fakeProcess{ended(0)}}
	w.run()
	if w.started != 1 {
		t.Errorf("%d starts, want 1", w.started)
	}
}

// A second daemon ends by itself: the app watches the one that runs and counts
// no restart for it.
func TestSupervisorAdoptsTheDaemonThatRuns(t *testing.T) {
	w := &world{t: t, starts: crashes(1)}
	s := w.supervisor()
	finds := 0
	s.Find = func() (Daemon, bool) {
		if finds++; finds == 2 {
			return ended(0), true
		}
		return nil, false
	}
	s.Run(context.Background())
	if w.started != 1 || finds != 2 {
		t.Errorf("%d starts, %d looks", w.started, finds)
	}
}

// A daemon that cannot be watched is looked at again and again, and no second
// one is started next to it. When it is gone the app starts its own.
func TestSupervisorKeepsLookingAtADaemonItCannotWatch(t *testing.T) {
	w := &world{t: t, starts: []fakeProcess{ended(0)}}
	s := w.supervisor()
	looks := 0
	s.Find = func() (Daemon, bool) {
		if looks++; looks <= 3 {
			if w.started != 0 {
				t.Error("started a second daemon")
			}
			return nil, true
		}
		return nil, false
	}
	s.Run(context.Background())
	if looks != 4 || w.started != 1 || len(w.reports) != 0 {
		t.Errorf("%d looks, %d starts, reports %q", looks, w.started, w.reports)
	}
}

// Why it went is not known, so it counts as an unexpected end: three restarts,
// then the message.
func TestSupervisorCountsTheEndOfADaemonItCouldNotWatch(t *testing.T) {
	w := &world{t: t, starts: crashes(3)}
	s := w.supervisor()
	looks := 0
	s.Find = func() (Daemon, bool) {
		looks++
		return nil, looks == 1
	}
	s.Run(context.Background())
	if w.started != 3 || len(w.reports) != 1 || w.reports[0] != keepsStopping {
		t.Errorf("%d starts, reports %q", w.started, w.reports)
	}
}

// sight is what one look finds: a daemon that answers, else whether one holds
// its lock.
type sight struct {
	pid    int
	locked bool
	err    error // the lock cannot be looked at
}

// looking makes a finder that sees one sight after the other, one second apart.
// The last one stays.
func looking(sights []sight, reports *[]string) (*finder, *int) {
	now, looks := time.Time{}.Add(time.Hour), 0
	at := func() sight { return sights[min(looks, len(sights))-1] }
	return &finder{
		health: func() (int, bool) {
			looks++
			now = now.Add(time.Second)
			return at().pid, at().pid != 0
		},
		watch:  func(int) (Daemon, error) { return ended(0), nil },
		locked: func() (bool, error) { return at().locked, at().err },
		report: func(m string) { *reports = append(*reports, m) },
		now:    func() time.Time { return now },
		poll:   time.Microsecond,
		retry:  time.Microsecond,
	}, &looks
}

func found(t *testing.T, f *finder) (Daemon, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	d, runs := f.find(ctx)
	if ctx.Err() != nil {
		t.Fatal("the look did not end")
	}
	return d, runs
}

func repeat(s sight, n int) []sight { return slices.Repeat([]sight{s}, n) }

// A check that is not possible refuses: no daemon is started, the user hears it
// once, and it is tried again.
func TestFinderStartsNothingWhileItCannotCheck(t *testing.T) {
	var reports []string
	f, looks := looking(append(repeat(sight{err: errors.New("access is denied")}, 5), sight{}), &reports)
	if d, runs := found(t, f); d != nil || runs || *looks != 6 {
		t.Errorf("found %v, %v after %d looks", d, runs, *looks)
	}
	if len(reports) != 1 || !strings.HasPrefix(reports[0], cannotCheck) || !strings.Contains(reports[0], "access is denied") {
		t.Errorf("reports = %q", reports)
	}
}

// A daemon that holds its lock and never answers: after 60 s the user hears it,
// once, the wait goes on, and an answer ends it.
func TestFinderSaysOnceThatTheDaemonDoesNotAnswer(t *testing.T) {
	var reports []string
	f, looks := looking(append(repeat(sight{locked: true}, 200), sight{pid: 7}), &reports)
	saidAt := 0
	report := f.report
	f.report = func(m string) { saidAt = *looks; report(m) }
	if d, runs := found(t, f); d == nil || !runs || *looks != 201 {
		t.Errorf("found %v, %v after %d looks", d, runs, *looks)
	}
	if len(reports) != 1 || reports[0] != noAnswer || saidAt != 61 {
		t.Errorf("reports = %q, after %d seconds", reports, saidAt-1)
	}
}

func TestFinderIsQuietAboutASlowStart(t *testing.T) {
	var reports []string
	f, _ := looking(append(repeat(sight{locked: true}, 59), sight{pid: 7}), &reports)
	if d, _ := found(t, f); d == nil || len(reports) != 0 {
		t.Errorf("found %v, reports %q", d, reports)
	}
}

func TestFinderTellsAGoneDaemonFromOneItCannotWatch(t *testing.T) {
	var reports []string
	f, looks := looking([]sight{{pid: 7}, {}}, &reports)
	f.watch = func(int) (Daemon, error) { return nil, errGone } // it ended just now
	if d, runs := found(t, f); d != nil || runs || *looks != 2 {
		t.Errorf("gone: found %v, %v after %d looks", d, runs, *looks)
	}
	f, _ = looking([]sight{{pid: 7}}, &reports)
	f.watch = func(int) (Daemon, error) { return nil, errors.New("access is denied") }
	if d, runs := found(t, f); d != nil || !runs {
		t.Errorf("not ours: found %v, %v", d, runs)
	}
}

func TestFinderStartsNothingWhenTheAppEnds(t *testing.T) {
	var reports []string
	f, _ := looking([]sight{{locked: true}}, &reports)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if d, runs := f.find(ctx); d != nil || !runs {
		t.Errorf("found %v, %v", d, runs)
	}
}

func TestSupervisorWaitsWhileAnUpdateInstalls(t *testing.T) {
	w := &world{t: t, starts: []fakeProcess{ended(0)}, busy: 3}
	s := w.supervisor()
	installing := s.Installing
	s.Installing = func() bool {
		yes := installing()
		if yes && w.started != 0 {
			t.Error("started while an update installs")
		}
		return yes
	}
	s.Run(context.Background())
	if w.started != 1 {
		t.Errorf("%d starts", w.started)
	}
}

// The installer stops the daemon. That is not the user's stop: if the app is
// still there afterwards, the daemon runs again.
func TestSupervisorStartsAgainAfterAnUpdateStoppedTheDaemon(t *testing.T) {
	w := &world{t: t, starts: []fakeProcess{ended(0), ended(0)}}
	s := w.supervisor()
	asked := []bool{}
	answers := []bool{false, true, true, false} // before the first start, after its end, one wait, then over
	s.Installing = func() bool {
		var yes bool
		if len(asked) < len(answers) {
			yes = answers[len(asked)]
		}
		asked = append(asked, yes)
		return yes
	}
	s.Run(context.Background())
	if w.started != 2 || !slices.Contains(asked, true) || len(w.reports) != 0 {
		t.Errorf("%d starts, reports %q", w.started, w.reports)
	}
}

func TestSupervisorSaysWhyItCannotStart(t *testing.T) {
	w := &world{t: t}
	s := w.supervisor()
	s.Start = func() (Daemon, error) { return nil, errors.New("cloudferry.exe is missing") }
	s.Run(context.Background())
	if len(w.reports) != 1 || !strings.Contains(w.reports[0], "cloudferry.exe is missing") {
		t.Errorf("reports = %q", w.reports)
	}
}

// Quit in the tray ends the context: the supervisor returns and does nothing to
// the daemon (a Daemon can only be waited for).
func TestSupervisorReturnsOnQuitAndLeavesTheDaemon(t *testing.T) {
	d := make(fakeProcess)
	w := &world{t: t, starts: []fakeProcess{d}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s := w.supervisor()
	go func() { defer close(done); s.Run(ctx) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the supervisor did not return")
	}
	if len(w.reports) != 0 {
		t.Errorf("reports = %q", w.reports)
	}
	close(d)
}

// A dialog stays open until the user clicks OK: the looking goes on meanwhile,
// and no second dialog opens on top of it.
func TestFinderKeepsLookingWhileItsDialogIsOpen(t *testing.T) {
	var reports []string
	f, looks := looking(append(repeat(sight{err: errors.New("access is denied")}, 3),
		append(repeat(sight{locked: true}, 100), sight{})...), &reports)
	shown, ok := make(chan string, 2), make(chan struct{})
	f.report = oneAtATime(func(m string) { shown <- m; <-ok })
	if d, runs := found(t, f); d != nil || runs || *looks != 104 {
		t.Errorf("found %v, %v after %d looks", d, runs, *looks)
	}
	if m := <-shown; !strings.HasPrefix(m, cannotCheck) {
		t.Errorf("shown %q", m)
	}
	close(ok)
	select {
	case m := <-shown:
		t.Errorf("a second dialog: %q", m)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestOneAtATimeShowsAgainAfterTheDialogIsClosed(t *testing.T) {
	shown, ok := make(chan string), make(chan struct{})
	tell := oneAtATime(func(m string) { shown <- m; <-ok })
	tell("first")
	<-shown
	ok <- struct{}{}
	deadline := time.After(5 * time.Second)
	for {
		tell("second") // dropped as long as the first is still returning
		select {
		case m := <-shown:
			if m != "second" {
				t.Errorf("shown %q", m)
			}
			close(ok)
			return
		case <-deadline:
			t.Fatal("nothing is shown after the first dialog")
		case <-time.After(time.Millisecond):
		}
	}
}

// While the marker of a cut-off setup is there, nothing starts the daemon,
// neither the start of the app nor the restart after a crash.
func TestSupervisorStartsNoDaemonWhileTheSetupIsCutOff(t *testing.T) {
	mark := func(dir string) {
		if err := os.WriteFile(filepath.Join(dir, "update.pending"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, before := range map[string]bool{"at the start": true, "after a crash": false} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			w := &world{t: t, starts: crashes(2)}
			wantStarts := 0
			if before {
				mark(dir)
			} else {
				wantStarts = 1
			}
			s := w.supervisor()
			start := s.Start
			s.Start = unlessInterrupted(dir, func() (Daemon, error) {
				defer mark(dir) // the marker comes while the first one runs
				return start()
			})
			s.Run(context.Background())
			if w.started != wantStarts {
				t.Errorf("started %d times, want %d", w.started, wantStarts)
			}
			if len(w.reports) != 1 || w.reports[0] != cannotStart+interruptedText {
				t.Errorf("reports %q", w.reports)
			}
		})
	}
}
