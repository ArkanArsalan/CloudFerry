package rclonecmd

// A file that another program holds open without sharing cannot be moved to the
// trash, replaced or read. bisync fails on such a file and sets its listings
// aside. A run therefore does not start while such a file has to change, and a
// run that fails on one anyway gets its listings back and is tried again
// (FR-46).

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/fsutil"
)

// fileInUse reports whether another program holds the file at path, so that it
// cannot be read or, with replace, not moved or replaced. Only Windows does that.
var fileInUse = func(path string, replace bool) bool { return false }

// heldName is the list in a work dir of the files that a run failed on.
const heldName = "held.json"

// heldFollows are bisync's words, lower-cased, for what follows from a file that
// it could not read or write.
var heldFollows = []string{"there were io errors", "bisync aborted", "context canceled"}

// differRe matches what rclone's check of a conflict logs as an error, such as
// "md5 differ": it says what the two files are, not that something failed.
var differRe = regexp.MustCompile(`^(\S+ differ|file not in .+)$`)

// otherCause reports whether an error line (text: lower-cased, without the names
// of files) tells of a failure that a file held open by another program does not
// explain.
func otherCause(text string) bool {
	return !differRe.MatchString(text) &&
		!slices.ContainsFunc(heldFollows, func(s string) bool { return strings.Contains(text, s) }) &&
		!slices.ContainsFunc(patterns, func(p pattern) bool { return p.sig == sigInUse && strings.Contains(text, p.text) })
}

// listedFile is a file of a prior listing of bisync.
type listedFile struct {
	size int64
	mod  time.Time
}

// priorFiles reads the files of the prior listing of one side ("path1" or "path2").
func priorFiles(workDir, side string) map[string]listedFile {
	out := map[string]listedFile{}
	files, _ := filepath.Glob(filepath.Join(fsutil.GlobEscape(workDir), "*."+side+".lst"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			m := listedRe.FindStringSubmatch(strings.TrimRight(line, "\r"))
			if m == nil || m[1] != "-" {
				continue
			}
			name, err1 := strconv.Unquote(m[4])
			size, err2 := strconv.ParseInt(m[2], 10, 64)
			mod, err3 := time.Parse("2006-01-02T15:04:05.000000000-0700", m[3])
			if err1 == nil && err2 == nil && err3 == nil {
				out[name] = listedFile{size, mod}
			}
		}
	}
	return out
}

// sameAs reports whether a file of size and mod is the file l, as bisync
// compares them.
func (l listedFile) sameAs(size int64, mod time.Time) bool {
	return l.size == size && l.mod.Sub(mod).Abs() <= quickModWindow
}

type heldCheck struct {
	local string
	held  []string
}

// stat is the file at name under the local folder.
func (h *heldCheck) stat(name string) (os.FileInfo, bool) {
	fi, err := lstat(literalPath(localPath(h.local, name)))
	return fi, err == nil && fi.Mode().IsRegular()
}

func (h *heldCheck) check(name string, replace bool) {
	if _, ok := h.stat(name); ok && fileInUse(literalPath(localPath(h.local, name)), replace) && !slices.Contains(h.held, name) {
		h.held = append(h.held, name)
	}
}

// heldFiles names the files of the folder local that this run would have to
// read or replace and that another program holds open. cloud is the listing of
// the cloud now; the prior listings say what changed since the last run.
func heldFiles(local, workDir string, cloud []Entry) []string {
	h := heldCheck{local: local}
	before1, before2 := priorFiles(workDir, "path1"), priorFiles(workDir, "path2")
	inCloud := map[string]bool{}
	for _, e := range cloud {
		if e.IsDir {
			continue
		}
		inCloud[e.Name] = true
		fi, ok := h.stat(e.Name)
		if !ok || (listedFile{e.Size, e.ModTime}).sameAs(fi.Size(), fi.ModTime()) {
			continue // nothing to do, or the two sides agree
		}
		p2, ok2 := before2[e.Name]
		changedThere := !ok2 || !p2.sameAs(e.Size, e.ModTime)
		p1, ok1 := before1[e.Name]
		if changedThere || !ok1 || !p1.sameAs(fi.Size(), fi.ModTime()) {
			h.check(e.Name, changedThere)
		}
	}
	for name := range before2 {
		// Deleted in the cloud: the run removes the file here, unless it changed here.
		if fi, ok := h.stat(name); ok && !inCloud[name] {
			p1, ok1 := before1[name]
			h.check(name, ok1 && p1.sameAs(fi.Size(), fi.ModTime()))
		}
	}
	for _, name := range readHeld(workDir) {
		h.check(name, false)
	}
	slices.Sort(h.held)
	return h.held
}

// heldByLink names the files that the first link of preview p would read or
// replace and that another program holds open.
func heldByLink(local string, p engine.Preview) []string {
	h := heldCheck{local: local}
	for _, r := range p.Replaced {
		h.check(r.Path, r.Newer == engine.SideCloud)
	}
	for from := range p.LocalRenames {
		h.check(from, true)
	}
	for _, name := range p.OnlyLocal {
		h.check(name, false)
	}
	slices.Sort(h.held)
	return h.held
}

func readHeld(workDir string) []string {
	var names []string
	if b, err := os.ReadFile(filepath.Join(workDir, heldName)); err == nil {
		_ = json.Unmarshal(b, &names)
	}
	return names
}

// noteHeld keeps the files a run failed on, so that the next run looks at them
// first. Without the note that run fails once more and is repaired again.
func noteHeld(workDir string, names []string) {
	if b, err := json.Marshal(names); err == nil && len(names) > 0 {
		_ = writeFileAtomic(filepath.Join(workDir, heldName), b)
	}
}

// What a stop for a held file says happened, and what comes after closing it.
const (
	nothingSynced = "so nothing was synced"
	stoppedMidway = "so the sync stopped part way"
	triesAgain    = "; CloudFerry tries again by itself."
	linkAgain     = " and try again."
)

// heldMessage says which files another program has open.
func heldMessage(names []string, what, after string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = strconv.Quote(n)
	}
	open, them := "a file is", "it"
	switch {
	case len(quoted) > 3:
		open, them = fmt.Sprintf("%s and %d more files are", strings.Join(quoted[:3], ", "), len(quoted)-3), "them"
	case len(quoted) > 1:
		open, them = strings.Join(quoted, ", ")+" are", "them"
	case len(quoted) == 1:
		open = quoted[0] + " is"
	}
	return fmt.Sprintf("%s open in another program, %s. Close %s%s", open, what, them, after)
}

// afterHeld turns a run that failed on a held file into one that is tried
// again: bisync's prior listings are put back first.
func (r *Runner) afterHeld(ctx context.Context, workDir string, res *engine.Result) {
	switch res.Outcome {
	case engine.NeedsRepair:
		if !r.RepairSupported(ctx) || r.RepairListings(workDir) != nil {
			return
		}
	case engine.Retryable, engine.Fatal:
	default:
		return
	}
	noteHeld(workDir, res.ErrorPaths)
	res.Outcome, res.Message = engine.Retryable, heldMessage(res.ErrorPaths, stoppedMidway, triesAgain)
}
