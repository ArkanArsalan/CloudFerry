package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/syncer"
)

// stdin is where "Link now?" reads the answer (replaced in tests).
var stdin io.Reader = os.Stdin

// signalContext is cancelled by SIGINT or SIGTERM.
func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

const linkSynopsis = "cloudferry link [--yes] [--config file] <pair>"

func cmdLink(args []string, stdout, stderr io.Writer) int {
	fs, cfgFlag := cmdFlags("link")
	yes := fs.Bool("yes", false, "do not ask for confirmation")
	rest, code, done := parseArgs(fs, "link", linkSynopsis, args, 1, 1, stdout, stderr)
	if done {
		return code
	}
	if err := mayRun(); err != nil {
		fmt.Fprintf(stderr, "cloudferry link: %v\n", err)
		return 1
	}
	s, code := loadSetup("link", *cfgFlag, stderr)
	if s == nil {
		return code
	}
	p, err := s.pair(rest[0])
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry link: %v\n", err)
		return 1
	}
	if p.HomeMode {
		fmt.Fprintf(stderr, "cloudferry link: %s\n", homeModeLinkMsg(p.Name))
		return 1
	}
	ctx, cancel := signalContext()
	defer cancel()
	a, err := s.newApp(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry link: %v\n", err)
		return 1
	}
	local, problems := a.checkPair(p)
	if problems != nil {
		refuse(stderr, p.Name, problems)
		return 1
	}
	ignoreSyncSignal() // before the lock: a "sync now" meant for a daemon must not kill us
	lock, err := lockPair(s.env.Dirs.Runtime, p.Name, "link")
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry link: %v\n", err)
		return 1
	}
	defer lock.Release()

	pp := s.paths(p.Name)
	st, err := readState(pp.State)
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry link: %v\n", err)
		return 1
	}
	if st.Linked {
		fmt.Fprintf(stderr, "cloudferry link: pair %q is already linked (since %s). Use \"cloudferry run\" or \"cloudferry sync\".\n", p.Name, st.LinkedAt.Format(time.RFC1123))
		return 1
	}
	if err := pp.prepare(p, false); err != nil {
		fmt.Fprintf(stderr, "cloudferry link: %v\n", err)
		return 1
	}
	lreq := engine.LinkRequest{Local: local, Dest: dest(p), WorkDir: pp.WorkDir, TrashRoot: pp.Trash, FiltersFile: pp.Filters, KeepBoth: keepBoth(p)}

	if t, err := fsType(local); err == nil && (t == "tmpfs" || t == "ramfs") {
		fmt.Fprintf(stdout, "WARNING: %s is on a %s filesystem (kept in memory): its contents vanish on reboot, and CloudFerry would then see an empty folder.\n", local, t)
	}
	fmt.Fprintf(stdout, "Checking what differs between %s and %s ...\n", local, dest(p))
	pv, err := a.eng().PreviewLink(ctx, lreq)
	if err != nil {
		if errors.Is(err, engine.ErrAlreadyLinked) {
			fmt.Fprintf(stderr, "cloudferry link: this pair already has sync state in %s, so it was linked before. v0.1 cannot link a pair a second time.\n", pp.WorkDir)
		} else {
			fmt.Fprintf(stderr, "cloudferry link: could not preview the link: %v\n", err)
			notLinkedNote(stderr, p, local, false)
		}
		return 1
	}
	printPreview(stdout, p, local, pv)
	if !*yes {
		fmt.Fprint(stdout, "Link now? [y/N] ")
		line, _ := bufio.NewReader(stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			notLinkedNote(stdout, p, local, pv.CreatedRemote)
			return 1
		}
	}

	res, err := a.eng().ApplyLink(ctx, lreq, pv)
	if err != nil || res.Outcome != engine.OK {
		if err != nil {
			fmt.Fprintf(stderr, "cloudferry link: the link failed: %v\n", err)
		} else {
			what, said := failureText(res, p.Name, p.MaxDeletePercent)
			fmt.Fprintf(stderr, "cloudferry link: the link failed: %s\n", what)
			if said != "" {
				fmt.Fprintf(stderr, "  rclone said: %s\n", said)
			}
		}
		if len(res.LocalRenamed) > 0 {
			fmt.Fprintln(stderr, "These local files were already renamed (they are intact under their new names):")
			for _, r := range res.LocalRenamed {
				fmt.Fprintf(stderr, "  %s\n", r)
			}
		}
		if res.LinkStateKept != "" {
			fmt.Fprintf(stderr, "Running link again is safe; the incomplete link state was kept in %s\n", res.LinkStateKept)
		}
		if res.Outcome != engine.DuplicateNames { // that run may have moved files to the trash
			fmt.Fprint(stderr, "No file was deleted. ")
		}
		fmt.Fprintf(stderr, "Running \"cloudferry link %s\" again is safe.\n", p.Name)
		return 1
	}
	now := time.Now()
	err = writeState(pp.State, pairState{Linked: true, LinkedAt: now, AuthOKAt: now, Status: &syncer.Status{
		Name: p.Name, State: syncer.StateIdle, Outcome: engine.OK.String(), LastSync: now, LastAttempt: now}})
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry link: the link worked but the state file could not be written: %v\nRun \"cloudferry link %s\" again after fixing that.\n", err, p.Name)
		return 1
	}
	fmt.Fprintf(stdout, "Linked pair %q. Next step: run \"cloudferry run\" to keep it in sync (or \"cloudferry sync\" for one sync).\n", p.Name)
	fmt.Fprintln(stdout, "If cloudferry is already running (terminal or service), restart it so it picks up this pair.")
	return 0
}

// listMax is how many file names a preview lists before "and N more".
const listMax = 20

func printList(w io.Writer, items []string) {
	for i, it := range items {
		if i == listMax {
			fmt.Fprintf(w, "    and %d more\n", len(items)-listMax)
			return
		}
		fmt.Fprintf(w, "    %s\n", it)
	}
}

func printPreview(w io.Writer, p config.Pair, local string, pv engine.Preview) {
	fmt.Fprintf(w, "\nLink preview for pair %q\n", p.Name)
	fmt.Fprintf(w, "  Local folder: %s\n", local)
	if pv.CreatedRemote {
		fmt.Fprintf(w, "  Cloud folder: %s (did not exist; it was just created, empty)\n", dest(p))
	} else {
		fmt.Fprintf(w, "  Cloud folder: %s (already exists)\n", dest(p))
	}
	fmt.Fprintf(w, "\n  %d file(s) will be uploaded to the cloud:\n", len(pv.OnlyLocal))
	printList(w, pv.OnlyLocal)
	fmt.Fprintf(w, "  %d file(s) will be downloaded to this computer:\n", len(pv.OnlyRemote))
	printList(w, pv.OnlyRemote)
	if len(pv.Replaced) > 0 {
		fmt.Fprintf(w, "  %d file(s) exist on both sides with different content. The newer version wins; the older one goes to the CloudFerry trash:\n", len(pv.Replaced))
		for i, r := range pv.Replaced {
			if i == listMax {
				fmt.Fprintf(w, "    and %d more\n", len(pv.Replaced)-listMax)
				break
			}
			fmt.Fprintf(w, "    %s: the newer version is %s\n", r.Path, sideName(r.Newer))
		}
	}
	why := ""
	if !keepBoth(p) {
		why = " and no newer one (equal times)"
	}
	fmt.Fprintf(w, "  %d file(s) exist on both sides with different content%s. Both versions are kept:\n", len(pv.Differ), why)
	for i, d := range pv.Differ {
		if i == listMax {
			fmt.Fprintf(w, "    and %d more\n", len(pv.Differ)-listMax)
			break
		}
		fmt.Fprintf(w, "    %s: your local copy becomes %s, the cloud copy keeps the name %s\n", d, pv.LocalRenames[d], d)
	}
	fmt.Fprintf(w, "  %d file(s) are identical on both sides.\n", pv.Same)
	if pv.SizeOnly {
		fmt.Fprintln(w, "\n  WARNING: the cloud offers no checksums, so files were compared by size only.\n  A file whose content changed but whose size did not could be treated as identical.")
	}
	fmt.Fprintln(w, "\nNo file will be deleted by the link.")
}

// sideName is the plain name of a winner side.
func sideName(side string) string {
	if side == engine.SideLocal {
		return "on this computer"
	}
	return "in the cloud"
}

// notLinkedNote says honestly what a link that did not happen left behind.
// The preview writes the marker file on both sides; on Windows it can stop for
// a name before that (FR-46).
func notLinkedNote(w io.Writer, p config.Pair, local string, createdRemote bool) {
	fmt.Fprintln(w, "Not linked. No files were uploaded, downloaded, renamed or deleted.")
	if _, err := os.Lstat(filepath.Join(local, rclonecmd.MarkerName)); engine.CaseBlind && errors.Is(err, fs.ErrNotExist) {
		return
	}
	fmt.Fprintf(w, "Note: CloudFerry added the small marker file .cloudferry-marker to %s and to %s; it lets CloudFerry notice when a folder goes missing.\n", local, dest(p))
	if createdRemote {
		fmt.Fprintf(w, "The empty cloud folder %s was created.\n", dest(p))
	}
}

// homeModeLinkMsg is why a home mode pair is never linked as a whole (D-048).
func homeModeLinkMsg(pair string) string {
	return fmt.Sprintf("pair %q syncs your home folder; use `cloudferry folders home on %s <folder>`", pair, pair)
}
