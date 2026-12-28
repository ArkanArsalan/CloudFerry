package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
)

const cloudSynopsis = "cloudferry cloud ls|get|put|mkdir|mv|cp|rm [--config file] [--pair name] ..."

type cloudCommand struct {
	args             string // for the usage line
	minArgs, maxArgs int
	conflict         bool // takes --keep-both and --skip
	run              func(c *cloudCLI, args []string) error
}

var cloudCommands = map[string]cloudCommand{
	"ls":    {"[path]", 0, 1, false, (*cloudCLI).ls},
	"get":   {"[--to folder] [--keep-both|--skip] <path>...", 1, api.CloudPathsMax, true, (*cloudCLI).get},
	"put":   {"[--keep-both|--skip] <local file or folder>... <cloud folder>", 2, api.CloudPathsMax + 1, true, (*cloudCLI).put},
	"mkdir": {"<path>", 1, 1, false, (*cloudCLI).mkdir},
	"mv":    {"[--keep-both|--skip] <path>... <folder or new name>", 2, api.CloudPathsMax + 1, true, (*cloudCLI).mv},
	"cp":    {"[--keep-both|--skip] <path>... <folder>", 2, api.CloudPathsMax + 1, true, (*cloudCLI).cp},
	"rm":    {"<path>...", 1, api.CloudPathsMax, false, (*cloudCLI).rm},
}

const cloudHelp = `Work with your whole cloud drive through the running daemon. Cloud paths are
relative to its top ("/" or "" = the top). Nothing existing is overwritten.

  ls     list one folder (read-only)
  get    save files or folders to this computer (--to, default: here)
  put    upload files or folders
  mkdir  make a folder
  mv     move into a folder, or rename in place
  cp     copy into a folder
  rm     delete into the cloud's recycle bin; shows what would go and asks
`

type cloudCLI struct {
	cl             *api.Client
	pair           string
	to, conflict   string
	stdout, stderr io.Writer
}

// cmdCloud works on the pair's whole cloud drive (D-056, FR-45).
func cmdCloud(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintf(stdout, "Usage: %s\n\n%s", cloudSynopsis, cloudHelp)
		return 0
	}
	sub, ok := cloudCommands[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "cloudferry cloud: unknown subcommand %q\nUsage: %s\n", args[0], cloudSynopsis)
		return 2
	}
	name := "cloud " + args[0]
	fs, cfgFlag := cmdFlags(name)
	pairFlag := fs.String("pair", "", "pair name (default: the only pair)")
	var keepBoth, skip bool
	if sub.conflict {
		fs.BoolVar(&keepBoth, "keep-both", false, "if a name is taken, keep both")
		fs.BoolVar(&skip, "skip", false, "if a name is taken, leave that entry out")
	}
	c := &cloudCLI{stdout: stdout, stderr: stderr, to: "."}
	if args[0] == "get" {
		fs.StringVar(&c.to, "to", ".", "folder on this computer")
	}
	synopsis := "cloudferry " + name + " [--config file] [--pair name] " + sub.args
	rest, code, done := parseArgs(fs, name, synopsis, args[1:], sub.minArgs, sub.maxArgs, stdout, stderr)
	if done {
		return code
	}
	switch {
	case keepBoth && skip:
		fmt.Fprintf(stderr, "cloudferry %s: use --keep-both or --skip, not both\n", name)
		return 2
	case keepBoth:
		c.conflict = api.ConflictKeepBoth
	case skip:
		c.conflict = api.ConflictSkip
	}
	s, code := loadSetup("cloud", *cfgFlag, stderr)
	if s == nil {
		return code
	}
	c.pair = *pairFlag
	if c.pair == "" {
		if len(s.cfg.Pairs) != 1 {
			fmt.Fprintf(stderr, "cloudferry cloud: there are %d pairs; say which one with --pair\n", len(s.cfg.Pairs))
			return 2
		}
		c.pair = s.cfg.Pairs[0].Name
	}
	if _, err := s.pair(c.pair); err != nil {
		fmt.Fprintf(stderr, "cloudferry cloud: %v\n", err)
		return 1
	}
	c.cl = &api.Client{SocketPath: api.SocketPath(s.env.Dirs.Runtime)}
	if err := sub.run(c, rest); err != nil {
		if errors.Is(err, api.ErrNoDaemon) {
			fmt.Fprintln(stderr, "cloudferry cloud: cloudferry is not running; start it with `cloudferry run` or `cloudferry service install`")
		} else {
			fmt.Fprintf(stderr, "cloudferry cloud: %v\n", err)
		}
		return 1
	}
	return 0
}

// cloudArgs turns typed cloud paths into API paths ("/" = the top).
func cloudArgs(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = strings.Trim(a, "/")
	}
	return out
}

func (c *cloudCLI) ls(args []string) error {
	path := ""
	if len(args) == 1 {
		path = strings.Trim(args[0], "/")
	}
	l, err := c.cl.CloudList(c.pair, path)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(c.stdout, 0, 4, 2, ' ', 0)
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
		if e.GoogleDoc {
			size, note = "-", "(Google document)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", name, size, mod, note)
	}
	return tw.Flush()
}

// transfer runs one job to its end and prints what it made; Ctrl+C cancels it.
func (c *cloudCLI) transfer(req api.CloudJobRequest) error {
	ctx, cancel := signalContext()
	defer cancel()
	j, err := c.cl.CloudStartJob(c.pair, req)
	if err != nil {
		return err
	}
	for j.State == api.JobQueued || j.State == api.JobRunning {
		select {
		case <-ctx.Done():
			if err := c.cl.CloudCancelJob(c.pair, j.ID); err != nil {
				return err
			}
			return context.Canceled
		case <-time.After(300 * time.Millisecond):
		}
		l, err := c.cl.CloudJobs(c.pair)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(l, func(x api.CloudJob) bool { return x.ID == j.ID })
		if i < 0 {
			return errors.New("the daemon no longer knows this transfer")
		}
		j = l[i]
	}
	for _, r := range j.Results {
		fmt.Fprintln(c.stdout, r)
	}
	switch j.State {
	case api.JobFailed:
		return errors.New(j.Error)
	case api.JobCancelled:
		return errors.New("the transfer was cancelled")
	}
	return nil
}

func (c *cloudCLI) get(args []string) error {
	dest, err := filepath.Abs(c.to)
	if err != nil {
		return err
	}
	return c.transfer(api.CloudJobRequest{Kind: api.JobDownload, Paths: cloudArgs(args), Dest: dest, Conflict: c.conflict})
}

func (c *cloudCLI) put(args []string) error {
	last := len(args) - 1
	local := make([]string, last)
	for i, a := range args[:last] {
		abs, err := filepath.Abs(a)
		if err != nil {
			return err
		}
		local[i] = abs
	}
	return c.transfer(api.CloudJobRequest{Kind: api.JobUpload, Paths: local, Dest: strings.Trim(args[last], "/"), Conflict: c.conflict})
}

func (c *cloudCLI) cp(args []string) error {
	p := cloudArgs(args)
	last := len(p) - 1
	return c.transfer(api.CloudJobRequest{Kind: api.JobCopy, Paths: p[:last], Dest: p[last], Conflict: c.conflict})
}

func (c *cloudCLI) mkdir(args []string) error {
	_, err := c.cl.CloudMkdir(c.pair, strings.Trim(args[0], "/"))
	return err
}

// mv moves into a folder; one path to a new name in its own folder renames it.
func (c *cloudCLI) mv(args []string) error {
	p := cloudArgs(args)
	last := len(p) - 1
	srcs, dest := p[:last], p[last]
	if len(srcs) == 1 && !strings.HasSuffix(args[last], "/") && dest != "" {
		from, _ := splitCloud(srcs[0])
		if parent, name := splitCloud(dest); parent == from {
			l, err := c.cl.CloudList(c.pair, parent)
			if err != nil {
				return err
			}
			if !slices.ContainsFunc(l.Entries, func(e api.CloudEntry) bool { return e.IsDir && e.Name == name }) {
				_, err := c.cl.CloudRename(c.pair, srcs[0], name)
				return err
			}
		}
	}
	out, err := c.leavesSync(srcs, dest)
	if err != nil {
		return err
	}
	if out {
		fmt.Fprintln(c.stdout, "This moves out of the synced folder: the next sync moves the copies on this computer to CloudFerry's trash.")
		if !confirm(c.stdout, "Move") {
			return errors.New("nothing was moved")
		}
	}
	r, err := c.cl.CloudMove(c.pair, srcs, dest, c.conflict)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.stdout, "Moved %d.\n", r.Moved)
	return nil
}

// leavesSync reports whether a move takes entries from a folder that is synced
// to this computer into one that is not.
func (c *cloudCLI) leavesSync(srcs []string, dest string) (bool, error) {
	to, err := c.cl.CloudList(c.pair, dest)
	if err != nil || to.LocalDir != "" {
		return false, err
	}
	for _, src := range srcs {
		parent, _ := splitCloud(src)
		from, err := c.cl.CloudList(c.pair, parent)
		if err != nil || from.LocalDir != "" {
			return err == nil, err
		}
	}
	return false, nil
}

// confirm asks a yes/no question; anything but yes is no.
func confirm(w io.Writer, question string) bool {
	fmt.Fprintf(w, "%s? [y/N] ", question)
	line, _ := bufio.NewReader(stdin).ReadString('\n')
	a := strings.ToLower(strings.TrimSpace(line))
	return a == "y" || a == "yes"
}

func (c *cloudCLI) rm(args []string) error {
	pv, err := c.cl.CloudDeletePreview(c.pair, cloudArgs(args))
	if err != nil {
		return err
	}
	fmt.Fprintf(c.stdout, "This deletes %d file(s) and %d folder(s), %d bytes, into the %s.\n", pv.Files, pv.Folders, pv.Bytes, pv.Bin)
	if pv.LocalFiles > 0 {
		fmt.Fprintf(c.stdout, "%d of them are synced to this computer; the next sync moves those copies to CloudFerry's trash.\n", pv.LocalFiles)
	}
	if !confirm(c.stdout, "Delete") {
		return errors.New("nothing was deleted")
	}
	r, err := c.cl.CloudDelete(c.pair, pv.Token)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.stdout, "Deleted %d.\n", r.Deleted)
	return nil
}
