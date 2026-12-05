package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/trash"
)

const trashUsageText = `Usage: cloudferry trash <list|restore|empty>

  list [pair]                          show what is in the local trash
  restore <pair> <run-id> <path>       put one file back into the sync folder
  empty [--yes] <pair>                 permanently delete the trash of a pair

Every command takes --config <file>.
`

const (
	trashListSynopsis    = "cloudferry trash list [--config file] [pair]"
	trashRestoreSynopsis = "cloudferry trash restore [--config file] <pair> <run-id> <path>"
	trashEmptySynopsis   = "cloudferry trash empty [--yes] [--config file] <pair>"
)

func cmdTrash(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, trashUsageText)
		return 2
	}
	switch args[0] {
	case "-h", "-help", "--help", "help":
		fmt.Fprint(stdout, trashUsageText)
		return 0
	case "list":
		return trashList(args[1:], stdout, stderr)
	case "restore":
		return trashRestore(args[1:], stdout, stderr)
	case "empty":
		return trashEmpty(args[1:], stdout, stderr)
	}
	fmt.Fprintf(stderr, "cloudferry trash: unknown command %q\n\n%s", args[0], trashUsageText)
	return 2
}

func humanSize(n int64) string {
	const k = 1024
	switch {
	case n < k:
		return fmt.Sprintf("%d B", n)
	case n < k*k:
		return fmt.Sprintf("%.1f KB", float64(n)/k)
	case n < k*k*k:
		return fmt.Sprintf("%.1f MB", float64(n)/(k*k))
	}
	return fmt.Sprintf("%.1f GB", float64(n)/(k*k*k))
}

func totalSize(items []trash.Item) (n int64) {
	for _, it := range items {
		n += it.Size
	}
	return n
}

func trashList(args []string, stdout, stderr io.Writer) int {
	fs, cfgFlag := cmdFlags("trash list")
	rest, code, done := parseArgs(fs, "trash list", trashListSynopsis, args, 0, 1, stdout, stderr)
	if done {
		return code
	}
	s, code := loadSetup("trash list", *cfgFlag, stderr)
	if s == nil {
		return code
	}
	names := rest
	if len(rest) == 0 {
		for _, p := range s.cfg.Pairs {
			names = append(names, p.Name)
		}
	}
	for _, name := range names {
		p, err := s.pair(name)
		if err != nil {
			fmt.Fprintf(stderr, "cloudferry trash list: %v\n", err)
			return 1
		}
		items, err := trash.Trash{Root: s.paths(p.Name).Trash}.List()
		if err != nil {
			fmt.Fprintf(stderr, "cloudferry trash list: pair %s: %v\n", p.Name, err)
			return 1
		}
		fmt.Fprintf(stdout, "Pair %s:\n", p.Name)
		if len(items) == 0 {
			fmt.Fprintln(stdout, "  trash is empty")
			continue
		}
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "  RUN ID\tTIME\tSIZE\tPATH")
		for _, it := range items {
			fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", it.RunID, it.RunTime.Local().Format("2006-01-02 15:04:05"), humanSize(it.Size), it.Path)
		}
		tw.Flush()
		fmt.Fprintf(stdout, "  total: %d files, %s\n", len(items), humanSize(totalSize(items)))
	}
	return 0
}

func trashRestore(args []string, stdout, stderr io.Writer) int {
	fs, cfgFlag := cmdFlags("trash restore")
	rest, code, done := parseArgs(fs, "trash restore", trashRestoreSynopsis, args, 3, 3, stdout, stderr)
	if done {
		return code
	}
	s, code := loadSetup("trash restore", *cfgFlag, stderr)
	if s == nil {
		return code
	}
	p, err := s.pair(rest[0])
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry trash restore: %v\n", err)
		return 1
	}
	ctx, cancel := signalContext()
	defer cancel()
	a, err := s.newApp(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry trash restore: %v\n", err)
		return 1
	}
	local, problems := a.checkPair(p)
	if problems != nil {
		refuse(stderr, p.Name, problems)
		return 1
	}
	tr := trash.Trash{Root: s.paths(p.Name).Trash}
	items, err := tr.List()
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry trash restore: %v\n", err)
		return 1
	}
	for _, it := range items {
		if it.RunID == rest[1] && it.Path == rest[2] {
			root, err := restoreRoot(s.paths(p.Name).Trash, s.paths(p.Name).WorkDir, local, it, a.checkHome)
			if err != nil {
				fmt.Fprintf(stderr, "cloudferry trash restore: %v\n", err)
				return 1
			}
			as, err := tr.Restore(it, root)
			if err != nil {
				fmt.Fprintf(stderr, "cloudferry trash restore: %v\n", err)
				return 1
			}
			fmt.Fprintf(stdout, "Restored to %s\nThe next sync uploads it to the cloud.\n", as)
			return 0
		}
	}
	fmt.Fprintf(stderr, "cloudferry trash restore: there is no file %q in run %s of pair %s (see \"cloudferry trash list %s\")\n", rest[2], rest[1], p.Name, p.Name)
	return 1
}

func trashEmpty(args []string, stdout, stderr io.Writer) int {
	fs, cfgFlag := cmdFlags("trash empty")
	yes := fs.Bool("yes", false, "do not ask for confirmation")
	rest, code, done := parseArgs(fs, "trash empty", trashEmptySynopsis, args, 1, 1, stdout, stderr)
	if done {
		return code
	}
	s, code := loadSetup("trash empty", *cfgFlag, stderr)
	if s == nil {
		return code
	}
	p, err := s.pair(rest[0])
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry trash empty: %v\n", err)
		return 1
	}
	// Emptying during a sync could remove files being moved into the trash
	// right now, so no other CloudFerry process may use the pair.
	lock, err := lockPair(s.env.Dirs.Runtime, p.Name, "trash")
	var le *lockedError
	switch {
	case errors.As(err, &le) && (le.Role == "" || le.Role == "run"):
		fmt.Fprintln(stderr, "cloudferry trash empty: stop cloudferry first (systemctl --user stop cloudferry, or Ctrl-C) \u2014 emptying the trash during a sync could remove files being moved there right now")
		return 1
	case errors.As(err, &le):
		fmt.Fprintf(stderr, "cloudferry trash empty: a one-time %s for pair %s is running right now; try again when it has finished\n", le.Role, p.Name)
		return 1
	case err != nil:
		fmt.Fprintf(stderr, "cloudferry trash empty: %v\n", err)
		return 1
	}
	defer lock.Release()
	tr := trash.Trash{Root: s.paths(p.Name).Trash}
	items, err := tr.List()
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry trash empty: %v\n", err)
		return 1
	}
	if len(items) == 0 {
		fmt.Fprintln(stdout, "trash is empty")
		return 0
	}
	if !*yes {
		fmt.Fprintf(stdout, "Permanently delete %d files (%s) from the trash of pair %s? [y/N] ", len(items), humanSize(totalSize(items)), p.Name)
		line, _ := bufio.NewReader(stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintln(stdout, "Nothing was deleted.")
			return 0
		}
	}
	n, err := tr.Empty()
	units.PruneHomeRuns(s.paths(p.Name).Trash)
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry trash empty: %v (removed %d files)\n", err, n)
		return 1
	}
	fmt.Fprintf(stdout, "Deleted %d files from the trash of pair %s.\n", n, p.Name)
	return 0
}

// purgeTrashes purges every daemon pair's trash now and then every hour until
// ctx ends. Retention comes from pair.TrashExpired; "forever" never expires.
func purgeTrashes(ctx context.Context, a *app, pairs func() []*pairDaemon, log *slog.Logger) {
	purge := func() {
		if a.cfg.Daemon.OwnConfig { // set-aside copies of CloudFerry's own config only (D-064)
			purgeUnreadableConfigs(filepath.Dir(a.cfg.Daemon.RcloneConfig), time.Now(), log)
		}
		for _, d := range pairs() {
			n, err := trash.Trash{Root: a.paths(d.pair.Name).Trash}.Purge(d.pair.TrashExpired, time.Now())
			if err != nil {
				log.Warn("cannot purge the trash", "pair", d.pair.Name, "error", err.Error())
			}
			units.PruneHomeRuns(a.paths(d.pair.Name).Trash)
			if n > 0 {
				log.Info("trash purged: files older than the retention time were removed", "pair", d.pair.Name, "files", n)
			}
		}
	}
	purge()
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			purge()
		}
	}
}
