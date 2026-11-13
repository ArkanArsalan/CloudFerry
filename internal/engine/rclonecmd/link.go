package rclonecmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ErrAlreadyLinked: the work dir already holds bisync listings. v0.1 supports
// the first link only (D-030).
var ErrAlreadyLinked = errors.New("rclonecmd: pair already has bisync state; only a first link is supported")

// ErrPreviewStale: the differences changed since the preview was made.
var ErrPreviewStale = errors.New("rclonecmd: the folders changed since the preview; preview again")

// LinkRequest has the same meaning and validation as Request (no delete guard
// or force fields: a link deletes nothing).
type LinkRequest struct {
	Local, Dest, WorkDir, TrashRoot, FiltersFile string
}

// Preview is the read-only picture of what a first link will do (FR-10).
type Preview struct {
	OnlyLocal     []string          // will be uploaded
	OnlyRemote    []string          // will be downloaded
	Differ        []string          // on both sides with different content: local copy renamed, both kept
	Same          int               // identical on both sides
	LocalRenames  map[string]string // original local path -> new free name (D-030)
	SizeOnly      bool              // no common hash even with --download
	CreatedRemote bool              // the cloud folder did not exist and was created
	Token         string            // fingerprint of the lists and renames
}

const markerContent = "CloudFerry marker. Do not delete: it protects against syncing an empty or missing folder.\n"

func (r LinkRequest) request() Request {
	return Request{Local: r.Local, Dest: r.Dest, WorkDir: r.WorkDir, TrashRoot: r.TrashRoot,
		FiltersFile: r.FiltersFile, MaxDeletePercent: 1}
}

// linkArgs builds the arguments of the first-link resync. This is the ONLY
// place in the code base that passes --resync (invariant I1); it never passes
// --force.
func linkArgs(req LinkRequest, trashDir, rcloneConfig string) []string {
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
	if r.RcloneConfig != "" {
		args = append([]string{"--config", r.RcloneConfig}, args...)
	}
	cmd := exec.CommandContext(ctx, r.RclonePath, args...)
	cmd.Env = buildEnv(os.Environ())
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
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

func (r *Runner) linkPrecheck(req LinkRequest) error {
	if err := r.check(); err != nil {
		return err
	}
	if err := validate(req.request()); err != nil {
		return err
	}
	if lsts, _ := filepath.Glob(filepath.Join(req.WorkDir, "*.lst")); len(lsts) > 0 {
		return ErrAlreadyLinked
	}
	return nil
}

// PreviewLink shows what a first link would do. It changes no user file; it
// only creates the cloud folder and the marker (FR-38b, FR-10).
func (r *Runner) PreviewLink(ctx context.Context, req LinkRequest) (Preview, error) {
	if err := r.linkPrecheck(req); err != nil {
		return Preview{}, err
	}
	var p Preview
	// Cloud folder: lsf exits 3 when the directory does not exist.
	_, errOut, exit, err := r.rcloneRun(ctx, "lsf", "--max-depth", "1", req.Dest)
	if err != nil {
		return Preview{}, err
	}
	switch exit {
	case 0:
	case 3:
		if _, errOut, exit, err = r.rcloneRun(ctx, "mkdir", req.Dest); err != nil {
			return Preview{}, err
		} else if exit != 0 {
			return Preview{}, fmt.Errorf("rclonecmd: creating the cloud folder failed (exit %d): %s", exit, strings.TrimSpace(errOut))
		}
		p.CreatedRemote = true
	default:
		return Preview{}, fmt.Errorf("rclonecmd: listing the cloud folder failed (exit %d): %s", exit, strings.TrimSpace(errOut))
	}
	// Marker: local file if missing; copy to the cloud keeping its mtime,
	// never overwriting an existing cloud marker.
	lm := filepath.Join(req.Local, MarkerName)
	if _, err := os.Lstat(lm); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(lm, []byte(markerContent), 0o644); err != nil {
			return Preview{}, err
		}
	} else if err != nil {
		return Preview{}, err
	}
	if _, errOut, exit, err = r.rcloneRun(ctx, "copyto", "--ignore-existing", lm, strings.TrimRight(req.Dest, "/")+"/"+MarkerName); err != nil {
		return Preview{}, err
	} else if exit != 0 {
		return Preview{}, fmt.Errorf("rclonecmd: copying the marker failed (exit %d): %s", exit, strings.TrimSpace(errOut))
	}
	cmp, err := r.compare(ctx, req)
	if err != nil {
		return Preview{}, err
	}
	cmp.fill(&p, req.Local)
	return p, nil
}

// ApplyLink performs the first link for a preview the user confirmed. It
// refuses (ErrPreviewStale, nothing changed) when the differences changed.
//
// Case-clash files are renamed locally first. If a later step fails, the
// renamed files are intact under their new names; they are listed in
// Result.LocalRenamed and in the error text, and running the preview again
// is safe.
func (r *Runner) ApplyLink(ctx context.Context, req LinkRequest, p Preview) (Result, error) {
	if err := r.linkPrecheck(req); err != nil {
		return Result{}, err
	}
	cmp, err := r.compare(ctx, req)
	if err != nil {
		return Result{}, err
	}
	var now Preview
	cmp.fill(&now, req.Local)
	if now.Token != p.Token {
		return Result{}, ErrPreviewStale
	}
	if r.InnerMounts != nil {
		mounts, err := r.InnerMounts(req.Local)
		if err != nil {
			return Result{}, fmt.Errorf("rclonecmd: reading mount table: %w", err)
		}
		if len(mounts) > 0 {
			return Result{}, &InnerMountError{Mounts: mounts}
		}
	}
	var done []string
	// fail wraps err with the renames already done (if any).
	fail := func(res Result, err error) (Result, error) {
		res.LocalRenamed = done
		if len(done) > 0 {
			err = fmt.Errorf("%w; local files already renamed: %s", err, strings.Join(done, ", "))
		}
		return res, err
	}
	for _, from := range sortedKeys(now.LocalRenames) {
		to := now.LocalRenames[from]
		src, dst := filepath.Join(req.Local, filepath.FromSlash(from)), filepath.Join(req.Local, filepath.FromSlash(to))
		if _, err := os.Lstat(dst); err == nil {
			return fail(Result{}, fmt.Errorf("rclonecmd: rename target %q exists", to))
		}
		if err := os.Rename(src, dst); err != nil {
			return fail(Result{}, fmt.Errorf("rclonecmd: renaming %q failed: %w", from, err))
		}
		done = append(done, from+" -> "+to)
	}
	if err := os.MkdirAll(req.WorkDir, 0o700); err != nil {
		return fail(Result{}, err)
	}
	res, err := r.resyncOnce(ctx, req)
	if err == nil && res.Outcome == NeedsRelink {
		// "Modtime not equal ... out of sync" (spike item 14): the failed
		// attempt equalised the mtimes, so exactly one retry with a new trash dir.
		res, err = r.resyncOnce(ctx, req)
	}
	if err != nil || res.Outcome != OK {
		// A failed first link must not block the next attempt (D-034).
		kept, kerr := keepFailedLinkState(req)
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
	res.LocalRenamed = done
	if res.Outcome != OK && len(done) > 0 {
		res.Message += " (local files already renamed: " + strings.Join(done, ", ") + ")"
	}
	return res, nil
}

// keepFailedLinkState moves the bisync files of a failed first link (*.lst,
// *.lst-*, *.lck in the work dir, and the filters .md5 if it lives there) into
// <workdir>/failed-<UTC timestamp>/. Nothing is deleted. It returns the new
// directory, or "" when there was nothing to move.
func keepFailedLinkState(req LinkRequest) (string, error) {
	var files []string
	for _, pat := range []string{"*.lst", "*.lst-*", "*.lck"} {
		m, err := filepath.Glob(filepath.Join(globEscape(req.WorkDir), pat))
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
	if len(files) == 0 {
		return "", nil
	}
	dir := filepath.Join(req.WorkDir, "failed-"+time.Now().UTC().Format("20060102T150405.000000000Z"))
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	for _, f := range files {
		if err := os.Rename(f, filepath.Join(dir, filepath.Base(f))); err != nil {
			return dir, err
		}
	}
	return dir, nil
}

// resyncOnce runs linkArgs with a fresh trash run dir, removed again if empty.
func (r *Runner) resyncOnce(ctx context.Context, req LinkRequest) (Result, error) {
	trash, err := makeTrashDir(req.TrashRoot, req.Local)
	if err != nil {
		return Result{}, err
	}
	defer os.Remove(trash)
	return r.execute(ctx, linkArgs(req, trash, r.RcloneConfig), trash, nil)
}

// compareResult is the parsed `rclone check --combined` output.
type compareResult struct {
	onlyLocal, onlyRemote, differ []string
	same                          int
	sizeOnly                      bool
}

// compare runs rclone check, retrying once with --download when the sides
// share no hash type.
func (r *Runner) compare(ctx context.Context, req LinkRequest) (compareResult, error) {
	run := func(download bool) (compareResult, bool, error) {
		args := []string{"check", req.Local, req.Dest, "--combined", "-", "--filter-from", req.FiltersFile}
		if download {
			args = append(args, "--download")
		}
		out, errOut, exit, err := r.rcloneRun(ctx, args...)
		if err != nil {
			return compareResult{}, false, err
		}
		if exit != 0 && exit != 1 { // 1 = differences found
			return compareResult{}, false, fmt.Errorf("rclonecmd: check failed (exit %d): %s", exit, strings.TrimSpace(errOut))
		}
		noHash, bad := checkErrors(errOut)
		if bad != "" {
			return compareResult{}, false, fmt.Errorf("rclonecmd: check reported an error: %s", bad)
		}
		c, err := parseCombined(out)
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

// fill copies the lists into p, plans the renames and computes the token.
func (c compareResult) fill(p *Preview, local string) {
	p.OnlyLocal, p.OnlyRemote, p.Differ, p.Same, p.SizeOnly = c.onlyLocal, c.onlyRemote, c.differ, c.same, c.sizeOnly
	taken := map[string]bool{}
	for _, l := range [][]string{c.onlyLocal, c.onlyRemote, c.differ} {
		for _, n := range l {
			taken[n] = true
		}
	}
	p.LocalRenames = planRenames(c.differ, taken, local)
	p.Token = token(p)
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
			if taken[cand] {
				continue
			}
			if _, err := os.Lstat(filepath.Join(local, filepath.FromSlash(cand))); err == nil {
				continue
			}
			taken[cand] = true
			renames[orig] = cand
			break
		}
	}
	return renames
}

func sortedKeys(m map[string]string) []string {
	k := make([]string, 0, len(m))
	for key := range m {
		k = append(k, key)
	}
	sort.Strings(k)
	return k
}

// token hashes the sorted lists and the renames; entries are NUL separated.
func token(p *Preview) string {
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
	return fmt.Sprintf("%x", h.Sum(nil))
}
