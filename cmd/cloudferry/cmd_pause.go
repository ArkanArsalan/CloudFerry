package main

import (
	"errors"
	"fmt"
	"io"

	"github.com/bezon/cloudferry/internal/ipc"
)

const (
	pauseSynopsis  = "cloudferry pause [--config file] <pair>"
	resumeSynopsis = "cloudferry resume [--config file] <pair>"
)

func cmdPause(args []string, stdout, stderr io.Writer) int {
	return pauseResume("pause", pauseSynopsis, args, stdout, stderr)
}

func cmdResume(args []string, stdout, stderr io.Writer) int {
	return pauseResume("resume", resumeSynopsis, args, stdout, stderr)
}

// pauseResume needs the daemon: pausing is its state, and it survives restarts.
func pauseResume(cmd, synopsis string, args []string, stdout, stderr io.Writer) int {
	fs, cfgFlag := cmdFlags(cmd)
	rest, code, done := parseArgs(fs, cmd, synopsis, args, 1, 1, stdout, stderr)
	if done {
		return code
	}
	s, code := loadSetup(cmd, *cfgFlag, stderr)
	if s == nil {
		return code
	}
	p, err := s.pair(rest[0])
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry %s: %v\n", cmd, err)
		return 1
	}
	cl := &ipc.Client{SocketPath: ipc.SocketPath(s.env.Dirs.Runtime)}
	call, msg := cl.Pause, "paused: no new syncs start, changes are still recorded (resume with \"cloudferry resume %s\")\n"
	if cmd == "resume" {
		call, msg = cl.Resume, "resumed: syncing again (a sync was requested)\n"
	}
	if _, err = call(p.Name); err != nil {
		if errors.Is(err, ipc.ErrNoDaemon) {
			fmt.Fprintf(stderr, "cloudferry %s: cloudferry is not running; start it with `cloudferry run` or `cloudferry service install`\n", cmd)
		} else {
			fmt.Fprintf(stderr, "cloudferry %s: %v\n", cmd, err)
		}
		return 1
	}
	if cmd == "pause" {
		fmt.Fprintf(stdout, "pair %s "+msg, p.Name, p.Name)
	} else {
		fmt.Fprintf(stdout, "pair %s "+msg, p.Name)
	}
	return 0
}
