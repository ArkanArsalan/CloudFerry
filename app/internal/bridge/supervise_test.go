package bridge

import (
	"context"
	"errors"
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

func TestSupervisorStartsNoSecondDaemonNextToOneItCannotWatch(t *testing.T) {
	w := &world{t: t}
	s := w.supervisor()
	s.Find = func() (Daemon, bool) { return nil, true }
	s.Run(context.Background())
	if w.started != 0 {
		t.Errorf("%d starts", w.started)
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
