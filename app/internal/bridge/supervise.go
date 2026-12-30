package bridge

import (
	"context"
	"slices"
	"time"
)

// Where the app itself starts the background program (Windows), it starts it
// again after an unexpected end, at most maxRestarts times in restartWindow.
const (
	maxRestarts   = 3
	restartWindow = 10 * time.Minute
)

const (
	cannotStart   = "CloudFerry cannot start syncing: "
	keepsStopping = "Syncing is not running: CloudFerry's background program keeps stopping. Quit CloudFerry and open it again to try once more."
)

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

	now  func() time.Time
	poll time.Duration // how often Installing is asked again
}

// Run returns when ctx ends, when the daemon was stopped on purpose (exit code
// 0), or when it cannot be kept running.
func (s *Supervisor) Run(ctx context.Context) {
	var restarts []time.Time
	crashed := false
	for s.waitForUpdate(ctx) {
		d, runs := s.Find()
		if d == nil {
			if runs {
				return
			}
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
		select {
		case <-ctx.Done():
		case <-time.After(s.poll):
		}
	}
	return false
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
