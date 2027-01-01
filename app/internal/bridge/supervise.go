package bridge

import (
	"context"
	"errors"
	"log"
	"slices"
	"sync/atomic"
	"time"

	"github.com/ArkanArsalan/CloudFerry/app/internal/update"
)

// Where the app itself starts the background program (Windows), it starts it
// again after an unexpected end, at most maxRestarts times in restartWindow.
const (
	maxRestarts   = 3
	restartWindow = 10 * time.Minute
)

// How long a daemon may hold its lock without answering before the user hears
// of it, and how long to wait after a look that was not possible.
const (
	hungAfter  = 60 * time.Second
	retryAfter = 10 * time.Second
)

const (
	cannotStart   = "CloudFerry cannot start syncing: "
	keepsStopping = "Syncing is not running: CloudFerry's background program keeps stopping. Quit CloudFerry and open it again to try once more."
	noAnswer      = "CloudFerry's background program is running but does not answer, so syncing may have stopped. CloudFerry keeps waiting for it. If this goes on, sign out of Windows and in again."
	cannotCheck   = "CloudFerry cannot check whether its background program is running, so it does not start it. It keeps trying. The problem: "
)

// interruptedText: the setup was cut off while it replaced the programs.
const interruptedText = "The last update of CloudFerry was interrupted, so its parts may be of two versions. " +
	"Syncing is stopped until the setup has run again: download CloudFerry from " +
	"https://github.com/ArkanArsalan/CloudFerry/releases and run it."

// unlessInterrupted is start, which is refused while the programs in dir may be
// of two versions (update.Interrupted).
func unlessInterrupted(dir string, start func() (Daemon, error)) func() (Daemon, error) {
	return func() (Daemon, error) {
		if update.Interrupted(dir) {
			return nil, errors.New(interruptedText)
		}
		return start()
	}
}

// errGone: the daemon ended before it could be watched.
var errGone = errors.New("no such process")

// Daemon is a running background program. It can only be waited for: nothing
// here ends it, so quitting the app leaves it running.
type Daemon interface {
	Wait() (exitCode int)
}

// Supervisor keeps one daemon running.
type Supervisor struct {
	// Find looks for a daemon that already runs. runs without a Daemon means
	// there is one that cannot be watched.
	Find       func() (d Daemon, runs bool)
	Start      func() (Daemon, error)
	Installing func() bool // an update replaces the programs
	Report     func(message string)

	now   func() time.Time
	poll  time.Duration // how often Installing is asked again
	retry time.Duration // when a daemon that cannot be watched is looked at again
}

// Run returns when ctx ends, when the daemon was stopped on purpose (exit code
// 0), or when it cannot be kept running.
func (s *Supervisor) Run(ctx context.Context) {
	var restarts []time.Time
	crashed := false
	for s.waitForUpdate(ctx) {
		d, runs := s.Find()
		if d == nil && runs {
			// It runs and cannot be watched: look again later. Why it went will
			// not be known, so that counts as an unexpected end.
			crashed = true
			pause(ctx, s.retry)
			continue
		}
		if d == nil {
			if crashed {
				now := s.now()
				restarts = slices.DeleteFunc(restarts, func(t time.Time) bool { return now.Sub(t) >= restartWindow })
				if len(restarts) == maxRestarts {
					s.Report(keepsStopping)
					return
				}
				restarts = append(restarts, now)
			}
			var err error
			if d, err = s.Start(); err != nil {
				s.Report(cannotStart + err.Error())
				return
			}
		}
		code, ended := exitCode(ctx, d)
		if !ended {
			return
		}
		// The installer of an update stops the daemon too: that is neither the
		// user's stop nor a failure.
		updating := s.Installing()
		if code == 0 && !updating {
			return
		}
		crashed = !updating
	}
}

// waitForUpdate waits while an update installs; false when ctx ended.
func (s *Supervisor) waitForUpdate(ctx context.Context) bool {
	for ctx.Err() == nil {
		if !s.Installing() {
			return true
		}
		pause(ctx, s.poll)
	}
	return false
}

// pause waits for d, or until ctx ends.
func pause(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func exitCode(ctx context.Context, d Daemon) (code int, ended bool) {
	c := make(chan int, 1)
	go func() { c <- d.Wait() }()
	select {
	case code = <-c:
		return code, true
	case <-ctx.Done():
		return 0, false
	}
}

// oneAtATime shows a message without waiting for the user to close it, so that
// the caller goes on trying. While one is open, further ones only go to the log.
func oneAtATime(show func(message string)) func(string) {
	var open atomic.Bool
	return func(message string) {
		if !open.CompareAndSwap(false, true) {
			log.Print(message)
			return
		}
		go func() {
			defer open.Store(false)
			show(message)
		}()
	}
}

// finder looks for the daemon that already runs.
type finder struct {
	health func() (pid int, answers bool)
	watch  func(pid int) (Daemon, error) // errGone: it ended just now
	locked func() (bool, error)          // a daemon holds its lock
	report func(message string)

	now         func() time.Time
	poll, retry time.Duration

	toldUnwatched bool // that goes to the log once, not at every look
}

// find returns the daemon that runs, as Supervisor.Find does. While one starts
// or stops (it holds its lock and does not answer), and while that cannot be
// told, find waits: there are never two.
func (f *finder) find(ctx context.Context) (Daemon, bool) {
	var silentSince time.Time
	toldSilent, toldUnchecked := false, false
	for ctx.Err() == nil {
		wait := f.poll
		if pid, answers := f.health(); answers {
			d, err := f.watch(pid)
			if err == nil {
				return d, true
			}
			if !errors.Is(err, errGone) {
				if !f.toldUnwatched {
					f.toldUnwatched = true
					log.Printf("cannot watch the daemon (PID %d): %v", pid, err)
				}
				return nil, true
			}
		} else {
			switch locked, err := f.locked(); {
			case err != nil:
				silentSince, wait = time.Time{}, f.retry
				if !toldUnchecked {
					toldUnchecked = true
					f.report(cannotCheck + err.Error())
				}
			case !locked:
				return nil, false
			case silentSince.IsZero():
				silentSince = f.now()
			case !toldSilent && f.now().Sub(silentSince) >= hungAfter:
				toldSilent = true
				f.report(noAnswer)
			}
		}
		pause(ctx, wait)
	}
	return nil, true // the app ends: start nothing
}
