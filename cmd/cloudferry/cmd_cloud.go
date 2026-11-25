package main

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/ArkanArsalan/CloudFerry/api"
)

const cloudSynopsis = "cloudferry cloud ls [--config file] [--pair name] [path]"

// cmdCloud looks into the pair's whole iCloud Drive. It only reads (D-056).
func cmdCloud(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintf(stdout, "Usage: %s\n\nls: list one folder of your iCloud Drive (path is relative to its top; no path = the top).\n"+
			"    Read-only: nothing is downloaded, changed or deleted. The pair's iCloud folder is marked.\n", cloudSynopsis)
		return 0
	}
	if args[0] != "ls" {
		fmt.Fprintf(stderr, "cloudferry cloud: unknown subcommand %q\nUsage: %s\n", args[0], cloudSynopsis)
		return 2
	}
	fs, cfgFlag := cmdFlags("cloud ls")
	pairFlag := fs.String("pair", "", "pair name (default: the only pair)")
	rest, code, done := parseArgs(fs, "cloud ls", cloudSynopsis, args[1:], 0, 1, stdout, stderr)
	if done {
		return code
	}
	s, code := loadSetup("cloud", *cfgFlag, stderr)
	if s == nil {
		return code
	}
	name := *pairFlag
	if name == "" {
		if len(s.cfg.Pairs) != 1 {
			fmt.Fprintf(stderr, "cloudferry cloud: there are %d pairs; say which one with --pair\n", len(s.cfg.Pairs))
			return 2
		}
		name = s.cfg.Pairs[0].Name
	}
	p, err := s.pair(name)
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry cloud: %v\n", err)
		return 1
	}
	path := ""
	if len(rest) == 1 {
		path = strings.Trim(rest[0], "/")
	}
	cl := &api.Client{SocketPath: api.SocketPath(s.env.Dirs.Runtime)}
	l, err := cl.CloudList(p.Name, path)
	if err != nil {
		if errors.Is(err, api.ErrNoDaemon) {
			fmt.Fprintln(stderr, "cloudferry cloud: cloudferry is not running; start it with `cloudferry run` or `cloudferry service install`")
		} else {
			fmt.Fprintf(stderr, "cloudferry cloud: %v\n", err)
		}
		return 1
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	for _, e := range l.Entries {
		name, size := e.Name, fmt.Sprint(e.Size)
		if e.IsDir {
			name += "/"
			size = "-"
		} else if e.Size < 0 {
			size = "?"
		}
		mod := "-"
		if !e.ModTime.IsZero() {
			mod = e.ModTime.Local().Format("2006-01-02 15:04")
		}
		note := ""
		switch e.Sync {
		case "cloud_folder":
			note = "(synced folder of this pair)"
		case "on":
			note = "(syncing)"
		case "off":
			note = "(not synced)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", name, size, mod, note)
	}
	tw.Flush()
	return 0
}
