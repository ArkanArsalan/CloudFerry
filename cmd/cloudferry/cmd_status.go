package main

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/bezon/cloudferry/internal/syncer"
)

const statusSynopsis = "cloudferry status [--config file] [pair]"

// errWriter remembers the first write error so a failed write to stdout gives
// a non-zero exit code.
type errWriter struct {
	w   io.Writer
	err error
}

func (e *errWriter) Write(p []byte) (int, error) {
	n, err := e.w.Write(p)
	if err != nil && e.err == nil {
		e.err = err
	}
	return n, err
}

// ago renders a time as a relative phrase.
func ago(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	d := time.Since(t)
	switch {
	case d < 5*time.Second:
		return "just now"
	case d < time.Minute:
		return fmt.Sprintf("%d seconds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d minutes ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}

func listLimited(w io.Writer, label string, items []string, max int) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(w, "  %s:\n", label)
	for i, it := range items {
		if i == max {
			fmt.Fprintf(w, "    and %d more\n", len(items)-max)
			break
		}
		fmt.Fprintf(w, "    %s\n", it)
	}
}

// cmdStatus reads the state files and lock files. It never takes a lock and
// never runs rclone.
func cmdStatus(args []string, stdout, stderr io.Writer) int {
	fs, cfgFlag := cmdFlags("status")
	rest, code, done := parseArgs(fs, "status", statusSynopsis, args, 0, 1, stdout, stderr)
	if done {
		return code
	}
	s, code := loadSetup("status", *cfgFlag, stderr)
	if s == nil {
		return code
	}
	pairs := s.cfg.Pairs
	if len(rest) == 1 {
		p, err := s.pair(rest[0])
		if err != nil {
			fmt.Fprintf(stderr, "cloudferry status: %v\n", err)
			return 1
		}
		pairs = pairs[:0:0]
		pairs = append(pairs, p)
	}
	w := &errWriter{w: stdout}
	daemonPID := 0 // a live "run" holder
	otherPID, otherRole := 0, ""
	for _, p := range s.cfg.Pairs {
		path := s.paths(p.Name).Lock
		if locked, err := isLocked(path); err != nil || !locked {
			continue // the PID file alone is not proof: it may be stale
		}
		pid, role := readLockInfo(path)
		if pid <= 0 {
			continue
		}
		if role == "" || role == "run" {
			daemonPID = pid
		} else {
			otherPID, otherRole = pid, role
		}
	}
	for _, p := range pairs {
		pp := s.paths(p.Name)
		fmt.Fprintf(w, "%s: %s \u2194 %s\n", p.Name, p.Local, dest(p))
		st, err := readState(pp.State)
		if err != nil {
			fmt.Fprintf(w, "  state file problem: %v\n\n", err)
			continue
		}
		if !st.Linked {
			fmt.Fprintf(w, "  linked:      no (run \"cloudferry link %s\")\n", p.Name)
		} else {
			fmt.Fprintf(w, "  linked:      yes, %s\n", ago(st.LinkedAt))
		}
		if st.Status == nil {
			fmt.Fprint(w, "  state:       no information yet (the daemon has not run for this pair)\n\n")
			continue
		}
		ss := st.Status
		fmt.Fprintf(w, "  state:       %s\n", ss.State)
		if ss.Reason != "" {
			fmt.Fprintf(w, "  reason:      %s\n", ss.Reason)
		}
		fmt.Fprintf(w, "  last sync:   %s\n", ago(ss.LastSync))
		fmt.Fprintf(w, "  pending:     %d change(s) waiting to be synced\n", ss.Pending)
		if ss.Outcome != "" {
			fmt.Fprintf(w, "  last result: %s (%s)\n", ss.Outcome, ago(ss.LastAttempt))
		}
		if daemonPID == 0 {
			fmt.Fprintf(w, "  note:        this was recorded %s; the daemon is not running, so it may be out of date\n", ago(st.UpdatedAt))
		}
		listLimited(w, "conflicts (both versions are kept)", ss.Conflicts, 10)
		listLimited(w, "skipped by the sync", ss.Skipped, 10)
		if ss.State == syncer.StateBlocked {
			listLimited(w, "files the stopped sync would have deleted (nothing was deleted)", ss.WouldDelete, 10)
		}
		listLimited(w, "folders the watcher skipped", st.WatchSkipped, 10)
		listLimited(w, "folders the watcher could not read", st.WatchUnreadable, 10)
		if st.WatchError != "" {
			fmt.Fprintf(w, "  watcher:     %s\n", strings.TrimSpace(st.WatchError))
		}
		fmt.Fprintln(w)
	}
	if daemonPID > 0 {
		fmt.Fprintf(w, "daemon running (PID %d)\n", daemonPID)
	} else if otherPID > 0 {
		fmt.Fprintf(w, "a one-time %s is running (PID %d); the daemon is not running\n", otherRole, otherPID)
	} else {
		fmt.Fprintln(w, "daemon not running")
	}
	if w.err != nil {
		fmt.Fprintf(stderr, "cloudferry status: cannot write to standard output: %v\n", w.err)
		return 1
	}
	return 0
}
