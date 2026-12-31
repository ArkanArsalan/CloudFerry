package main

import (
	"cmp"
	"context"
	"errors"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// The right-click menu of File Explorer starts the app with
// `--action <name> --path <abs>`. The menu only says what the user chose:
// whether the path is synced is asked of the daemon again here.

// action is one such request; the zero value is none.
type action struct{ name, path string }

var actionNames = []string{"sync", "conflicts", "web", "pause"}

// How long an action waits for a daemon that is just starting. A pause or
// resume that happens long after it was chosen would be a surprise.
const (
	actionWait      = time.Minute
	actionPauseWait = 15 * time.Second
	actionPoll      = 200 * time.Millisecond
)

// parseAction reads the request from args, which start with the program name.
// asked says that there is an --action at all; a.name is "" unless the name is
// known and the path is an absolute path on this computer.
func parseAction(args []string) (a action, asked bool) {
	var name, path string
	for i := 1; i < len(args); i++ {
		flag, val, hasVal := strings.Cut(args[i], "=")
		if flag != "--action" && flag != "--path" {
			continue
		}
		asked = asked || flag == "--action"
		if !hasVal {
			if i+1 >= len(args) {
				break
			}
			i++
			val = args[i]
		}
		if flag == "--action" {
			name = val
		} else {
			path = val
		}
	}
	// Explorer puts a drive as "C:\" into the command line, where \" means a
	// quote. No Windows path has one, so a last quote was that backslash.
	if p, cut := strings.CutSuffix(path, `"`); cut {
		path = p + `\`
	}
	network := len(path) > 1 && strings.Trim(path[:2], `\/`) == ""
	if !asked || !slices.Contains(actionNames, name) || !filepath.IsAbs(path) || network || strings.ContainsAny(path, "\x00\"") {
		return action{}, asked
	}
	return action{name, filepath.Clean(path)}, true
}

// actionDaemon is what an action asks of the daemon (api.Client).
type actionDaemon interface {
	FileStatus(paths []string) ([]api.FileState, error)
	Pair(name string) (api.Pair, error)
	Sync(name string) error
	Pause(name string) (api.Pair, error)
	Resume(name string) (api.Pair, error)
}

type actions struct {
	daemon                actionDaemon
	openCloud             func(pair string) error
	conflicts             func(path string) // shows the window
	report                func(message string)
	wait, pauseWait, poll time.Duration
}

var actionFailed = map[string]string{
	"sync":      "CloudFerry could not sync now.",
	"conflicts": "CloudFerry could not show the conflict versions.",
	"web":       "CloudFerry could not open the cloud.",
	"pause":     "CloudFerry could not pause or resume syncing.",
}

// do carries out a. A path that is not synced does nothing; a failure is told
// to the user.
func (r *actions) do(ctx context.Context, a action) {
	if a.name == "" {
		return
	}
	if err := r.run(ctx, a); err != nil {
		m := actionFailed[a.name] + "\n\n" + err.Error()
		log.Print(m)
		r.report(m)
	}
}

func (r *actions) run(ctx context.Context, a action) error {
	wait := r.wait
	if a.name == "pause" {
		wait = r.pauseWait
	}
	at, err := r.status(ctx, a.path, wait)
	if err != nil || at.Pair == "" || at.State == "outside" || at.State == "off" || at.State == "ignored" {
		return err
	}
	p, err := r.daemon.Pair(at.Pair)
	if err != nil || !p.Linked || p.SignedOut {
		return err
	}
	switch a.name {
	case "sync":
		return r.daemon.Sync(p.Name)
	case "web":
		return r.openCloud(p.Name)
	case "conflicts":
		r.conflicts(a.path)
	case "pause":
		if p.Paused {
			_, err = r.daemon.Resume(p.Name)
		} else {
			_, err = r.daemon.Pause(p.Name)
		}
		return err
	}
	return nil
}

// status asks the daemon about path until it answers, at most wait: the app
// may only just have started it. A later answer counts as none.
func (r *actions) status(ctx context.Context, path string, wait time.Duration) (api.FileState, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		states, err := r.daemon.FileStatus([]string{path})
		if ctx.Err() != nil {
			return api.FileState{}, cmp.Or(err, errors.New("the background program did not answer in time"))
		}
		if err == nil && len(states) == 1 {
			return states[0], nil
		}
		if err == nil {
			err = errors.New("the background program gave no answer about this path")
		}
		select {
		case <-ctx.Done():
			return api.FileState{}, err
		case <-time.After(r.poll):
		}
	}
}
