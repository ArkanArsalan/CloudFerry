package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/history"
)

const (
	logSynopsis   = "cloudferry log [--config file] [--pair name] [--kind transfer|conflict|error|sync] [-n 50] [search text]"
	watchSynopsis = "cloudferry watch [--config file]"
)

// daemonError prints a client error; "not running" gets the usual hint.
func daemonError(cmd string, err error, stderr io.Writer) int {
	if errors.Is(err, api.ErrNoDaemon) {
		fmt.Fprintf(stderr, "cloudferry %s: cloudferry is not running; start it with `cloudferry run` or `cloudferry service install`\n", cmd)
	} else {
		fmt.Fprintf(stderr, "cloudferry %s: %v\n", cmd, err)
	}
	return 1
}

// cmdLog prints the daemon's history, newest first. The history belongs to
// the daemon, so this needs it running.
func cmdLog(args []string, stdout, stderr io.Writer) int {
	fs, cfgFlag := cmdFlags("log")
	pair := fs.String("pair", "", "only this pair")
	kind := fs.String("kind", "", "only this kind: transfer, conflict, error or sync")
	n := fs.Int("n", 50, "how many entries to show (1 to 500)")
	rest, code, done := parseArgs(fs, "log", logSynopsis, args, 0, 20, stdout, stderr)
	if done {
		return code
	}
	if *n < 1 || *n > history.MaxLimit {
		fmt.Fprintf(stderr, "cloudferry log: -n must be from 1 to %d\n", history.MaxLimit)
		return 2
	}
	s, code := loadSetup("log", *cfgFlag, stderr)
	if s == nil {
		return code
	}
	cl := &api.Client{SocketPath: api.SocketPath(s.env.Dirs.Runtime)}
	es, _, err := cl.History(history.Filter{Pair: *pair, Kind: *kind, Q: strings.Join(rest, " "), Limit: *n})
	if err != nil {
		return daemonError("log", err, stderr)
	}
	if len(es) == 0 {
		fmt.Fprintln(stdout, "no history entries match")
		return 0
	}
	for _, e := range es {
		what := strings.TrimSpace(e.Op + " " + e.Path)
		if e.Message != "" {
			what = strings.TrimSpace(what + " " + e.Message)
		}
		fmt.Fprintf(stdout, "%s  %-10s %-9s %s\n", e.Time.Local().Format("2006-01-02 15:04:05"), e.Pair, e.Kind, what)
	}
	return 0
}

// cmdWatch prints the live event stream, one line per event, until Ctrl-C.
func cmdWatch(args []string, stdout, stderr io.Writer) int {
	fs, cfgFlag := cmdFlags("watch")
	if _, code, done := parseArgs(fs, "watch", watchSynopsis, args, 0, 0, stdout, stderr); done {
		return code
	}
	s, code := loadSetup("watch", *cfgFlag, stderr)
	if s == nil {
		return code
	}
	ctx, cancel := signalContext()
	defer cancel()
	cl := &api.Client{SocketPath: api.SocketPath(s.env.Dirs.Runtime)}
	ch, err := cl.Events(ctx, -1)
	if err != nil {
		return daemonError("watch", err, stderr)
	}
	for ev := range ch {
		fmt.Fprintf(stdout, "%s  #%d %-10s %-9s %s\n", ev.Time.Local().Format("15:04:05"), ev.Seq, ev.Pair, ev.Kind, ev.Data)
	}
	if ctx.Err() == nil {
		fmt.Fprintln(stderr, "cloudferry watch: the connection to cloudferry was closed")
		return 1
	}
	return 0
}
