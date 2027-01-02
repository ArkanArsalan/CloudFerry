package rclonecmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/fsutil"
)

const markerContent = "CloudFerry marker. Do not delete: it protects against syncing an empty or missing folder.\n"

func linkAsRequest(r engine.LinkRequest) engine.Request {
	return engine.Request{Local: r.Local, Dest: r.Dest, WorkDir: r.WorkDir, TrashRoot: r.TrashRoot,
		FiltersFile: r.FiltersFile, MaxDeletePercent: 1, TopLevelOnly: r.TopLevelOnly}
}

// linkArgs builds the arguments of the first-link resync. This is the ONLY
// place in the code base that passes --resync (invariant I1); it never passes
// --force.
func linkArgs(req engine.LinkRequest, trashDir, rcloneConfig string) []string {
	a := []string{
		"bisync", req.Local, req.Dest,
		"--resync", "--resync-mode", "path2",
		"--workdir", req.WorkDir,
		"--backup-dir1", trashDir,
		"--check-access",
		"--check-filename", MarkerName,
		"--filters-file", req.FiltersFile,
		"--create-empty-src-dirs",
		"--compare", "size,modtime",
		"--suffix-keep-extension",
		"--use-json-log", "-v",
		"--stats", "1s",
	}
	if rcloneConfig != "" {
		a = append(a, "--config", rcloneConfig)
	}
	return a
}

// rcloneRun runs rclone without a shell and with the scrubbed environment.
// A non-zero exit is returned as exit, not as err.
func (r *Runner) rcloneRun(ctx context.Context, args ...string) (stdout, stderr string, exit int, err error) {
	return r.rcloneTap(ctx, nil, nil, args...)
}

// rcloneTap is rcloneRun that also hands every complete output line to onOut
// and onErr (either may be nil) while rclone runs. The callbacks run on the
// goroutines that copy the pipes, so they may be called concurrently.
func (r *Runner) rcloneTap(ctx context.Context, onOut, onErr func(line string), args ...string) (stdout, stderr string, exit int, err error) {
	if r.RcloneConfig != "" {
		args = append([]string{"--config", r.RcloneConfig}, args...)
	}
	cmd := exec.CommandContext(ctx, r.RclonePath, r.withKey(args)...)
	cmd.Env = buildEnv(os.Environ())
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = tapWriter(&out, onOut), tapWriter(&errb, onErr)
	runErr := cmd.Run()
	var ee *exec.ExitError
	switch {
	case runErr == nil:
		return out.String(), errb.String(), 0, nil
	case errors.As(runErr, &ee):
		if ctx.Err() != nil {
			return "", "", 0, ctx.Err()
		}
		return out.String(), errb.String(), ee.ExitCode(), nil
	default:
		return "", "", 0, fmt.Errorf("rclonecmd: starting rclone: %w", runErr)
	}
}

// lineTap buffers everything written and calls fn for each complete line.
type lineTap struct {
	buf     *bytes.Buffer
	partial []byte
	fn      func(string)
}

func tapWriter(buf *bytes.Buffer, fn func(string)) io.Writer {
	if fn == nil {
		return buf
	}
	return &lineTap{buf: buf, fn: fn}
}

func (t *lineTap) Write(p []byte) (int, error) {
	t.buf.Write(p)
	t.partial = append(t.partial, p...)
	for {
		i := bytes.IndexByte(t.partial, '\n')
		if i < 0 {
			return len(p), nil
		}
		t.fn(strings.TrimRight(string(t.partial[:i]), "\r"))
		t.partial = t.partial[i+1:]
	}
}

func (r *Runner) linkPrecheck(req engine.LinkRequest) error {
	if err := r.check(); err != nil {
		return err
	}
	if err := validate(linkAsRequest(req)); err != nil {
		return err
	}
	if lsts, _ := filepath.Glob(filepath.Join(fsutil.GlobEscape(req.WorkDir), "*.lst")); len(lsts) > 0 {
		return engine.ErrAlreadyLinked
	}
	return nil
}

// PreviewLink shows what a first link would do. It changes no user file; it
// only creates the cloud folder and the marker (FR-38b, FR-10).
func (r *Runner) PreviewLink(ctx context.Context, req engine.LinkRequest) (engine.Preview, error) {
	if err := r.linkPrecheck(req); err != nil {
		return engine.Preview{}, err
	}
	if err := r.leaveShortcutsOut(req); err != nil {
		return engine.Preview{}, err
	}
	if why, err := r.TwinPath(ctx, req.Dest); err != nil {
		return engine.Preview{}, err
	} else if why != "" {
		return engine.Preview{}, errors.New(why)
	}
	var p engine.Preview
	// Cloud folder: lsf exits 3 when the directory does not exist.
	_, errOut, exit, err := r.rcloneRun(ctx, "lsf", "--max-depth", "1", req.Dest)
	if err != nil {
		return engine.Preview{}, err
	}
	switch exit {
	case 0:
	case 3:
		if _, errOut, exit, err = r.rcloneRun(ctx, "mkdir", req.Dest); err != nil {
			return engine.Preview{}, err
		} else if exit != 0 {
			return engine.Preview{}, signInOr(exit, errOut, fmt.Errorf("rclonecmd: creating the cloud folder failed (exit %d): %s", exit, strings.TrimSpace(errOut)))
		}
		p.CreatedRemote = true
	default:
		return engine.Preview{}, signInOr(exit, errOut, fmt.Errorf("rclonecmd: listing the cloud folder failed (exit %d): %s", exit, strings.TrimSpace(errOut)))
	}
	if engine.CaseBlind {
		if _, stop, err := r.checkLink(ctx, req); err != nil {
			return engine.Preview{}, err
		} else if stop != nil {
			return engine.Preview{}, stopError(stop)
		}
	}
	// Marker: local file if missing; copy to the cloud keeping its mtime,
	// never overwriting an existing cloud marker.
	lm := filepath.Join(req.Local, MarkerName)
	if _, err := os.Lstat(lm); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(lm, []byte(markerContent), 0o644); err != nil {
			return engine.Preview{}, err
		}
	} else if err != nil {
		return engine.Preview{}, err
	}
	if _, errOut, exit, err = r.rcloneRun(ctx, "copyto", "--ignore-existing", lm, strings.TrimRight(req.Dest, "/")+"/"+MarkerName); err != nil {
		return engine.Preview{}, err
	} else if exit != 0 {
		return engine.Preview{}, signInOr(exit, errOut, fmt.Errorf("rclonecmd: copying the marker failed (exit %d): %s", exit, strings.TrimSpace(errOut)))
	}
	cmp, err := r.compare(ctx, req)
	if err != nil {
		return engine.Preview{}, err
	}
	cmp.fill(&p, req.Local, req.KeepBoth)
	return p, nil
}

// ApplyLink performs the first link for a preview the user confirmed. It
// refuses (engine.ErrPreviewStale, nothing changed) when the differences changed.
//
// Case-clash files are renamed locally first. If a later step fails, the
// renamed files are intact under their new names; they are listed in
// engine.Result.LocalRenamed and in the error text, and running the preview again
// is safe.
func (r *Runner) ApplyLink(ctx context.Context, req engine.LinkRequest, p engine.Preview) (engine.Result, error) {
	if err := r.linkPrecheck(req); err != nil {
		return engine.Result{}, err
	}
	if err := r.leaveShortcutsOut(req); err != nil {
		return engine.Result{}, err
	}
	if why, err := r.TwinPath(ctx, req.Dest); err != nil {
		return engine.Result{}, err
	} else if why != "" {
		return engine.Result{Outcome: engine.DuplicateNames, ExitCode: -1, Message: why}, nil
	}
	var names nameReport
	keepLocal := false // see saveReplaced
	if engine.CaseBlind {
		if held := heldByLink(req.Local, p); len(held) > 0 {
			return engine.Result{Outcome: engine.Retryable, ExitCode: -1, Message: heldMessage(held, nothingSynced, linkAgain), InUse: true}, nil
		}
		found, stop, err := r.checkLink(ctx, req)
		if err != nil {
			return engine.Result{}, err
		} else if stop != nil {
			return *stop, nil
		}
		args, _, remove, stop, err := r.gapArgs(ctx, req.Local, req.FiltersFile, &found)
		if err != nil {
			return engine.Result{}, err
		} else if stop != nil {
			return *stop, nil
		}
		remove() // the resync takes its rules from a later look at the folder
		names, keepLocal = found, !slices.Contains(args, ignoreCapitals)
	}
	cmp, err := r.compare(ctx, req)
	if err != nil {
		return engine.Result{}, err
	}
	var now engine.Preview
	cmp.fill(&now, req.Local, req.KeepBoth)
	if now.Token != p.Token {
		return engine.Result{}, engine.ErrPreviewStale
	}
	if !req.TopLevelOnly {
		if err := r.checkMounts(req.Local, req.FiltersFile); err != nil {
			return engine.Result{}, err
		}
	}
	var done []string
	// fail wraps err with the renames already done (if any).
	fail := func(res engine.Result, err error) (engine.Result, error) {
		res.LocalRenamed = done
		if len(done) > 0 {
			err = fmt.Errorf("%w; local files already renamed: %s", err, strings.Join(done, ", "))
		}
		return res, err
	}
	// D-051: the older version of each file changed on both sides goes to the
	// trash first. Nothing is overwritten before its old content is saved.
	if err := r.saveReplaced(ctx, req, now.Replaced, keepLocal); err != nil {
		return engine.Result{}, err
	}
	for _, from := range sortedKeys(now.LocalRenames) {
		to := now.LocalRenames[from]
		src, dst := filepath.Join(req.Local, filepath.FromSlash(from)), filepath.Join(req.Local, filepath.FromSlash(to))
		if _, err := os.Lstat(dst); err == nil {
			return fail(engine.Result{}, fmt.Errorf("rclonecmd: rename target %q exists", to))
		}
		if err := os.Rename(src, dst); err != nil {
			return fail(engine.Result{}, fmt.Errorf("rclonecmd: renaming %q failed: %w", from, err))
		}
		done = append(done, from+" -> "+to)
	}
	if err := os.MkdirAll(req.WorkDir, 0o700); err != nil {
		return fail(engine.Result{}, err)
	}
	if r.afterCheck != nil {
		r.afterCheck()
	}
	res, ran, err := r.resyncGuarded(ctx, req, names, keepLocal)
	if err == nil && res.Outcome == engine.NeedsRelink {
		// "Modtime not equal ... out of sync" (spike item 14): the failed
		// attempt equalised the mtimes, so exactly one retry with a new trash dir.
		res, _, err = r.resyncGuarded(ctx, req, names, keepLocal)
	}
	if ran && (err != nil || res.Outcome != engine.OK) {
		// A failed first link must not block the next attempt (D-034).
		kept, kerr := keepFailedLinkState(req, res.Log)
		res.LinkStateKept = kept
		if kerr != nil {
			if err == nil {
				res.Message += fmt.Sprintf(" (the incomplete link state could not be moved aside: %v)", kerr)
			} else {
				err = fmt.Errorf("%w (the incomplete link state could not be moved aside: %v)", err, kerr)
			}
		}
	}
	if err != nil {
		return fail(res, err)
	}
	if res.InUse && res.Outcome != engine.OK { // opened after the check: the user links again
		res.Outcome, res.Message = engine.Retryable, heldMessage(res.ErrorPaths, stoppedMidway, linkAgain)
	}
	res.LocalRenamed = done
	reportLeftOut(req.FiltersFile, &res)
	if res.Outcome == engine.OK || res.Outcome == engine.DuplicateNames && !res.Recheck { // the resync ran to its end
		for _, rp := range now.Replaced {
			res.Transfers = append(res.Transfers, engine.Transfer{Op: engine.OpReplaced, Path: rp.Path, Winner: rp.Newer})
		}
	}
	if res.Outcome != engine.OK && len(done) > 0 {
		res.Message += " (local files already renamed: " + strings.Join(done, ", ") + ")"
	}
	return res, nil
}

// resyncGuarded is resyncOnce behind the rules of gapArgs on Windows, whose
// check found names. The rules are taken from the folder as it is now: the
// comparison, the copies and a first attempt take long, and a file that the user
// renamed in that time must not be left out and written over. ran is false if
// no resync started: the rules could not be made, or the folder now needs the
// copies of saveReplaced that keepLocal asks for and it was made without.
func (r *Runner) resyncGuarded(ctx context.Context, req engine.LinkRequest, names nameReport, keepLocal bool) (res engine.Result, ran bool, err error) {
	var more []string
	defer func() { addSkipped(&res, names.skipped) }()
	if engine.CaseBlind {
		args, _, remove, stop, err := r.gapArgs(ctx, req.Local, req.FiltersFile, &names)
		if err != nil {
			return engine.Result{}, false, err
		} else if stop != nil {
			return *stop, false, nil
		}
		defer remove()
		if !keepLocal && !slices.Contains(args, ignoreCapitals) {
			return engine.Result{}, false, errors.New("rclonecmd: the folders changed while CloudFerry was linking, so the link was stopped; try again")
		}
		more = args
		// As in Sync: a junction may have been made since the first look.
		if !req.TopLevelOnly {
			if err := r.checkMounts(req.Local, req.FiltersFile); err != nil {
				return engine.Result{}, false, err
			}
		}
	}
	res, err = r.resyncOnce(ctx, req, more...)
	return res, true, err
}

// checkLink is the stop for the names of a first link or re-link, if any.
func (r *Runner) checkLink(ctx context.Context, req engine.LinkRequest) (names nameReport, stop *engine.Result, err error) {
	list, _, stop, err := r.listNames(ctx, req.Dest, req.FiltersFile)
	if stop != nil || err != nil {
		return nameReport{}, stop, err
	}
	names, stop, err = checkNames(req.Local, req.FiltersFile, list, engine.ThenTryAgain)
	names.dest = req.Dest
	return names, stop, err
}

// keepFailedLinkState moves the bisync files of a failed first link (*.lst,
// *.lst-*, *.lck in the work dir, and the filters .md5 if it lives there) into
// <workdir>/failed-<UTC timestamp>/. Nothing is deleted. rclone's log of the
// failed run is written there as rclone.log. It returns the new directory, or
// "" when there was nothing to move or write.
func keepFailedLinkState(req engine.LinkRequest, log []string) (string, error) {
	var files []string
	for _, pat := range []string{"*.lst", "*.lst-*", "*.lck"} {
		m, err := filepath.Glob(filepath.Join(fsutil.GlobEscape(req.WorkDir), pat))
		if err != nil {
			return "", err
		}
		files = append(files, m...)
	}
	if md5 := req.FiltersFile + ".md5"; filepath.Dir(md5) == filepath.Clean(req.WorkDir) {
		if _, err := os.Lstat(md5); err == nil {
			files = append(files, md5)
		}
	}
	if len(files) == 0 && len(log) == 0 {
		return "", nil
	}
	dir := filepath.Join(req.WorkDir, "failed-"+time.Now().UTC().Format("20060102T150405.000000000Z"))
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	if len(log) > 0 {
		if err := os.WriteFile(filepath.Join(dir, engine.FailedLogName), []byte(strings.Join(log, "\n")+"\n"), 0o600); err != nil {
			return dir, err
		}
	}
	for _, f := range files {
		if err := os.Rename(f, filepath.Join(dir, filepath.Base(f))); err != nil {
			return dir, err
		}
	}
	return dir, nil
}

// resyncOnce runs linkArgs with a fresh trash run dir, removed again if empty.
func (r *Runner) resyncOnce(ctx context.Context, req engine.LinkRequest, more ...string) (engine.Result, error) {
	trash, err := makeTrashDirIn(req.TrashRoot, req.Local, req.TopLevelOnly)
	if err != nil {
		return engine.Result{}, err
	}
	defer os.Remove(trash)
	return r.execute(ctx, append(linkArgs(req, trash, r.RcloneConfig), more...), true, nil, req.Dest, trash, req.OnProgress)
}

// compareResult is the parsed `rclone check --combined` output.
type compareResult struct {
	onlyLocal, onlyRemote, differ []string
	same                          int
	sizeOnly                      bool
	times                         map[string]fileTimes // differing files only; nil with keep-both
}

// quickModWindow is how far apart two modification times may be and still
// count as the same in a quick check (the coarsest precision of a cloud).
const quickModWindow = time.Second

// tally keeps the live counts of one comparison and reports them.
type tally struct {
	mu             sync.Mutex
	checked, total int
	last           string // the last file seen
	fn             func(engine.CheckProgress)
}

func (t *tally) report(file string) {
	if file == "" {
		file = t.last
	} else {
		t.last = file
	}
	if t.fn != nil {
		t.fn(engine.CheckProgress{Checked: t.checked, Total: t.total, File: file})
	}
}

// file counts one compared file.
func (t *tally) file(name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.checked++
	if t.total >= 0 && t.total < t.checked {
		t.total = t.checked
	}
	t.report(name)
}

// set records that checked files are done, the last one being file.
func (t *tally) set(checked int, file string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.checked = checked
	t.report(file)
}

// stats takes rclone's own total of the files to check.
func (t *tally) stats(totalChecks int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if totalChecks > t.total {
		t.total = totalChecks
	}
	if t.total < t.checked {
		t.total = t.checked
	}
	t.report("")
}

// compare runs rclone check, retrying once with --download when the sides
// share no hash type. With req.Quick it only compares size and time. Unless
// the pair keeps both versions, it also reads the modification times of the
// differing files (D-051).
func (r *Runner) compare(ctx context.Context, req engine.LinkRequest) (compareResult, error) {
	if req.Quick {
		return r.quickCompare(ctx, req)
	}
	c, err := r.checkCompare(ctx, req)
	if err != nil || req.KeepBoth || len(c.differ) == 0 {
		return c, err
	}
	c.times, err = r.modTimes(ctx, req, c.differ)
	return c, err
}

// modTimes lists the modification time of each file on both sides (lsjson
// --files-from-raw: only these files are looked at). A file that is not listed
// or has no readable time gets the zero time, which decides as a tie.
func (r *Runner) modTimes(ctx context.Context, req engine.LinkRequest, files []string) (map[string]fileTimes, error) {
	tmp, err := os.CreateTemp("", "cloudferry-files-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	for _, f := range files {
		if !strings.ContainsAny(f, "\n\r") { // such a name cannot be listed: it stays a tie
			fmt.Fprintln(tmp, f)
		}
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	list := func(dir string) (map[string]time.Time, error) {
		out, errOut, exit, err := r.rcloneRun(ctx, "lsjson", "-R", "--files-only", "--no-mimetype", "--files-from-raw", tmp.Name(), dir)
		if err != nil {
			return nil, err
		}
		if exit != 0 {
			return nil, signInOr(exit, errOut, fmt.Errorf("rclonecmd: reading the times in %s failed (exit %d): %s", dir, exit, strings.TrimSpace(plainLog(errOut))))
		}
		var items []struct {
			Path    string
			ModTime time.Time
		}
		if err := json.Unmarshal([]byte(out), &items); err != nil {
			return nil, fmt.Errorf("rclonecmd: reading the times of %s: %w", dir, err)
		}
		m := make(map[string]time.Time, len(items))
		for _, it := range items {
			m[it.Path] = it.ModTime
		}
		return m, nil
	}
	l, err := list(req.Local)
	if err != nil {
		return nil, err
	}
	rm, err := list(req.Dest)
	if err != nil {
		return nil, err
	}
	out := make(map[string]fileTimes, len(files))
	for _, f := range files {
		out[f] = fileTimes{l[f], rm[f]}
	}
	return out, nil
}

// fileTimes are the modification times of one file on this computer and in the
// cloud; the zero time means "could not be read".
type fileTimes struct{ local, remote time.Time }

// newer says which side has the newer version: engine.SideLocal, engine.SideCloud,
// or "" when the times are unreadable or within quickModWindow of each other
// (a tie: both versions are kept, D-051 c).
func (f fileTimes) newer() string {
	if f.local.IsZero() || f.remote.IsZero() {
		return ""
	}
	switch d := f.local.Sub(f.remote); {
	case d > quickModWindow:
		return engine.SideLocal
	case d < -quickModWindow:
		return engine.SideCloud
	}
	return ""
}

// checkCompare is the content comparison with rclone check.
func (r *Runner) checkCompare(ctx context.Context, req engine.LinkRequest) (compareResult, error) {
	run := func(download bool) (compareResult, bool, error) {
		t := &tally{total: -1, fn: req.OnCheck}
		args := []string{"check", req.Local, req.Dest, "--combined", "-", "--filter-from", req.FiltersFile,
			"--use-json-log", "--stats", "1s", "--stats-log-level", "NOTICE"}
		if download {
			args = append(args, "--download")
		}
		onOut := func(line string) {
			if len(line) >= 3 && line[1] == ' ' && line[2:] != MarkerName {
				t.file(line[2:])
			}
		}
		onErr := func(line string) {
			if _, st := parseLogLine(line); st != nil && st.TotalChecks > 0 {
				t.stats(st.TotalChecks)
			}
		}
		out, errOut, exit, err := r.rcloneTap(ctx, onOut, onErr, args...)
		if err != nil {
			return compareResult{}, false, err
		}
		plain := plainLog(errOut)
		if exit != 0 && exit != 1 { // 1 = differences found
			return compareResult{}, false, signInOr(exit, errOut, fmt.Errorf("rclonecmd: check failed (exit %d): %s", exit, strings.TrimSpace(plain)))
		}
		noHash, bad := checkErrors(plain)
		if bad != "" {
			return compareResult{}, false, signInOr(max(exit, 1), errOut, fmt.Errorf("rclonecmd: check reported an error: %s", bad))
		}
		// check compared only one of the two: the result is not the folder.
		if err := r.duplicateError(req.Dest, errOut); err != nil {
			return compareResult{}, false, err
		}
		c, err := parseCombined(out)
		t.mu.Lock()
		t.total = max(t.total, t.checked)
		t.report("")
		t.mu.Unlock()
		return c, noHash, err
	}
	c, noHash, err := run(false)
	if err != nil {
		return c, err
	}
	if noHash {
		if c, noHash, err = run(true); err != nil {
			return c, err
		}
		c.sizeOnly = noHash
	}
	return c, nil
}

// logStats is the part of rclone's JSON stats line that is used.
type logStats struct {
	TotalChecks int `json:"totalChecks"`
}

// parseLogLine reads one line of rclone's JSON log into its plain form
// ("ERROR : object: message") and its stats, if it is a stats line. A line
// that is not JSON is returned as it is.
func parseLogLine(line string) (plain string, st *logStats) {
	if !strings.HasPrefix(line, "{") {
		return line, nil
	}
	var l struct {
		Level, Msg, Object string
		Stats              *logStats
	}
	if json.Unmarshal([]byte(line), &l) != nil || l.Msg == "" {
		return line, nil
	}
	if l.Stats != nil {
		return "", l.Stats
	}
	msg := l.Msg
	if l.Object != "" {
		msg = l.Object + ": " + msg
	}
	return strings.ToUpper(l.Level) + " : " + msg, nil
}

// plainLog turns rclone's JSON log into plain lines, without the stats lines.
func plainLog(log string) string {
	var b strings.Builder
	for _, line := range strings.Split(log, "\n") {
		if p, st := parseLogLine(strings.TrimRight(line, "\r")); st == nil && p != "" {
			b.WriteString(p + "\n")
		}
	}
	return b.String()
}

// quickCompare compares the two sides by size and modification time only: it
// lists both (lsjson, no content is read or downloaded) and compares in Go.
// A file whose size is equal and whose time differs by at most quickModWindow
// is the same. A missed difference is safe: the first link keeps the cloud
// version and moves an overwritten local file to the trash (D-025).
func (r *Runner) quickCompare(ctx context.Context, req engine.LinkRequest) (compareResult, error) {
	type entry struct {
		size int64
		mod  time.Time
	}
	var times map[string]fileTimes
	list := func(dir string) (map[string]entry, error) {
		out, errOut, exit, err := r.rcloneRun(ctx, "lsjson", "-R", "--no-mimetype", "--filter-from", req.FiltersFile, dir)
		if err != nil {
			return nil, err
		}
		if exit != 0 {
			return nil, signInOr(exit, errOut, fmt.Errorf("rclonecmd: listing %s failed (exit %d): %s", dir, exit, strings.TrimSpace(plainLog(errOut))))
		}
		var items []struct {
			Path    string
			Size    int64
			ModTime time.Time
			IsDir   bool
		}
		if err := json.Unmarshal([]byte(out), &items); err != nil {
			return nil, fmt.Errorf("rclonecmd: reading the listing of %s: %w", dir, err)
		}
		m := make(map[string]entry, len(items))
		type key struct {
			path  string
			isDir bool
		}
		seen := map[key]bool{}
		for _, it := range items {
			// lsjson does not go through march: two cloud entries of one name
			// show up here as two items.
			k := key{it.Path, it.IsDir}
			if seen[k] && dir == req.Dest {
				if place := r.duplicatePlace(req.Dest); place != "" {
					return nil, errors.New(DuplicateNamesMessage(it.Path, place, false))
				}
			}
			seen[k] = true
			if !it.IsDir && it.Path != MarkerName {
				m[it.Path] = entry{it.Size, it.ModTime}
			}
		}
		return m, nil
	}
	t := &tally{total: -1, fn: req.OnCheck}
	t.report("")
	local, err := list(req.Local)
	if err != nil {
		return compareResult{}, err
	}
	remote, err := list(req.Dest)
	if err != nil {
		return compareResult{}, err
	}
	names := make([]string, 0, len(local)+len(remote))
	for n := range local {
		names = append(names, n)
	}
	for n := range remote {
		if _, ok := local[n]; !ok {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	t.mu.Lock()
	t.total = len(names)
	t.mu.Unlock()
	c := compareResult{sizeOnly: true}
	for i, n := range names {
		l, inL := local[n]
		rm, inR := remote[n]
		switch {
		case !inR:
			c.onlyLocal = append(c.onlyLocal, n)
		case !inL:
			c.onlyRemote = append(c.onlyRemote, n)
		case l.size != rm.size || l.mod.Sub(rm.mod).Abs() > quickModWindow:
			c.differ = append(c.differ, n)
			if times == nil {
				times = map[string]fileTimes{}
			}
			times[n] = fileTimes{l.mod, rm.mod}
		default:
			c.same++
		}
		if i%500 == 499 || i == len(names)-1 {
			t.set(i+1, n)
		}
	}
	c.times = times
	return c, nil
}

// checkErrors scans the plain-text log of rclone check. noHash reports the
// "no common hash" message; bad is the first ERROR line that is not a
// per-file difference message.
func checkErrors(log string) (noHash bool, bad string) {
	for _, line := range strings.Split(log, "\n") {
		low := strings.ToLower(line)
		if strings.Contains(low, "no common hash") || strings.Contains(low, "can't compare hashes") {
			noHash = true
			continue
		}
		_, msg, ok := strings.Cut(line, "ERROR : ")
		if !ok {
			continue
		}
		if strings.Contains(msg, ": file not in ") || strings.HasSuffix(msg, " differ") {
			continue // a per-file difference, normal here
		}
		if bad == "" {
			bad = strings.TrimSpace(msg)
		}
	}
	return noHash, bad
}

// parseCombined parses `--combined` lines: "+ only local", "- only remote",
// "* differ", "= same", "! error" (an error aborts). The marker is excluded.
func parseCombined(out string) (compareResult, error) {
	var c compareResult
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if len(line) < 3 || line[1] != ' ' {
			continue
		}
		name := line[2:]
		if name == MarkerName {
			continue
		}
		switch line[0] {
		case '+':
			c.onlyLocal = append(c.onlyLocal, name)
		case '-':
			c.onlyRemote = append(c.onlyRemote, name)
		case '*':
			c.differ = append(c.differ, name)
		case '=':
			c.same++
		case '!':
			return c, fmt.Errorf("rclonecmd: check could not compare %q", name)
		}
	}
	sort.Strings(c.onlyLocal)
	sort.Strings(c.onlyRemote)
	sort.Strings(c.differ)
	return c, nil
}

// fill copies the lists into p, decides every differing file (D-051: the
// newer side wins unless keepBoth or the times tie), plans the renames of the
// ones kept twice and computes the token.
func (c compareResult) fill(p *engine.Preview, local string, keepBoth bool) {
	p.OnlyLocal, p.OnlyRemote, p.Same, p.SizeOnly = c.onlyLocal, c.onlyRemote, c.same, c.sizeOnly
	p.Differ, p.Replaced = nil, nil
	for _, n := range c.differ {
		if side := c.times[n].newer(); !keepBoth && side != "" {
			p.Replaced = append(p.Replaced, engine.Replace{Path: n, Newer: side})
		} else {
			p.Differ = append(p.Differ, n)
		}
	}
	taken := map[string]bool{}
	for _, l := range [][]string{c.onlyLocal, c.onlyRemote, c.differ} {
		for _, n := range l {
			taken[nameKey(n)] = true
		}
	}
	p.LocalRenames = planRenames(p.Differ, taken, local)
	p.Token = token(p, c.times)
}

// planRenames gives every differing path a free name (D-030):
// dir/name.ext -> dir/name.local-copy.ext, then name.local-copy-2.ext, ...
// A name is free if it is in taken (listed on either side), planned already,
// or present in the local folder.
func planRenames(differ []string, taken map[string]bool, local string) map[string]string {
	if len(differ) == 0 {
		return nil
	}
	renames := map[string]string{}
	for _, orig := range differ {
		dir, base := "", orig
		if i := strings.LastIndex(orig, "/"); i >= 0 {
			dir, base = orig[:i+1], orig[i+1:]
		}
		stem, ext := base, ""
		if i := strings.LastIndex(base, "."); i > 0 { // a leading dot alone is not an extension
			stem, ext = base[:i], base[i:]
		}
		for n := 1; ; n++ {
			suffix := ".local-copy"
			if n > 1 {
				suffix += fmt.Sprintf("-%d", n)
			}
			cand := dir + stem + suffix + ext
			if taken[nameKey(cand)] {
				continue
			}
			if _, err := os.Lstat(filepath.Join(local, filepath.FromSlash(cand))); err == nil {
				continue
			}
			taken[nameKey(cand)] = true
			renames[orig] = cand
			break
		}
	}
	return renames
}

// nameKey is name as this system tells names apart.
func nameKey(name string) string {
	if engine.CaseBlind {
		return engine.FoldName(name)
	}
	return name
}

func sortedKeys(m map[string]string) []string {
	k := make([]string, 0, len(m))
	for key := range m {
		k = append(k, key)
	}
	sort.Strings(k)
	return k
}

// token hashes the sorted lists, the renames and the decisions with the times
// they rest on (a changed time makes the preview stale); entries are NUL separated.
func token(p *engine.Preview, times map[string]fileTimes) string {
	h := sha256.New()
	for i, l := range [][]string{p.OnlyLocal, p.OnlyRemote, p.Differ} {
		fmt.Fprintf(h, "list%d\x00", i)
		for _, n := range l {
			fmt.Fprintf(h, "%s\x00", n)
		}
	}
	for _, k := range sortedKeys(p.LocalRenames) {
		fmt.Fprintf(h, "rename\x00%s\x00%s\x00", k, p.LocalRenames[k])
	}
	for _, rp := range p.Replaced {
		t := times[rp.Path]
		fmt.Fprintf(h, "replace\x00%s\x00%s\x00%d\x00%d\x00", rp.Path, rp.Newer, t.local.UnixNano(), t.remote.UnixNano())
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// saveReplaced prepares the files that changed on both sides (D-051) before
// the resync, which lets the cloud win every remaining difference:
//   - cloud newer: nothing to do here. The resync downloads the cloud version and
//     --backup-dir1 moves the overwritten local file into the trash (pinned by a
//     real-rclone test); a failed resync leaves the local file in place. With
//     keepLocal a copy of the local file goes to the trash first: a resync that
//     leaves other spellings out (spellingRules) would write over a file that got
//     other capitals since the check without seeing it.
//   - local newer: the cloud (older) version is downloaded into a new trash run
//     and checked, and only then the local file is uploaded over it. The resync
//     then finds the two sides equal.
//
// Nothing is deleted. On any error it stops: what was already done is safe
// (every overwritten version is in the trash), and previewing again is fine.
func (r *Runner) saveReplaced(ctx context.Context, req engine.LinkRequest, files []engine.Replace, keepLocal bool) error {
	if len(files) == 0 {
		return nil
	}
	dir, err := makeTrashDirIn(req.TrashRoot, req.Local, req.TopLevelOnly)
	if err != nil {
		return err
	}
	defer os.Remove(dir) // only if empty
	for _, f := range files {
		if !filepath.IsLocal(filepath.FromSlash(f.Path)) {
			return fmt.Errorf("rclonecmd: refusing the path %q", f.Path)
		}
		local := filepath.Join(req.Local, filepath.FromSlash(f.Path))
		cloud := strings.TrimRight(req.Dest, "/") + "/" + f.Path
		older, what := cloud, "the cloud version of "+f.Path // the version that goes to the trash
		switch f.Newer {
		case engine.SideCloud: // the resync downloads it; the local file goes to the trash via --backup-dir1
			if !keepLocal {
				continue
			}
			older, what = local, "the version of "+f.Path+" on this computer"
		case engine.SideLocal: // the cloud file is the older one
		default:
			return fmt.Errorf("rclonecmd: no newer side for %s", f.Path)
		}
		saved := filepath.Join(dir, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(saved), 0o700); err != nil {
			return err
		}
		if _, errOut, exit, err := r.rcloneRun(ctx, "copyto", "--ignore-times", older, saved); err != nil {
			return err
		} else if exit != 0 {
			return signInOr(exit, errOut, fmt.Errorf("rclonecmd: saving %s in the trash failed (exit %d): %s", what, exit, strings.TrimSpace(plainLog(errOut))))
		}
		if fi, err := os.Lstat(saved); err != nil || !fi.Mode().IsRegular() {
			return fmt.Errorf("rclonecmd: %s was not saved in the trash; nothing was overwritten", what)
		}
		if f.Newer == engine.SideCloud {
			continue
		}
		if _, errOut, exit, err := r.rcloneRun(ctx, "copyto", "--ignore-times", local, cloud); err != nil {
			return err
		} else if exit != 0 {
			return signInOr(exit, errOut, fmt.Errorf("rclonecmd: uploading the newer %s failed (exit %d): %s", f.Path, exit, strings.TrimSpace(plainLog(errOut))))
		}
	}
	return nil
}
