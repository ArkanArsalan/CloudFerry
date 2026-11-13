package rclonecmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// DefaultStopTimeout is how long rclone gets after SIGTERM before it is
// killed (D-028: rclone needs about 31 s to stop gracefully).
const DefaultStopTimeout = 35 * time.Second

// ErrInnerMount is returned (wrapped, see InnerMountError) when a mount point
// lies inside the local folder. The syncer blocks the pair.
var ErrInnerMount = errors.New("rclonecmd: mount point inside the sync folder")

// InnerMountError lists the offending mount points; errors.Is(err, ErrInnerMount) holds.
type InnerMountError struct{ Mounts []string }

func (e *InnerMountError) Error() string {
	return ErrInnerMount.Error() + ": " + strings.Join(e.Mounts, ", ")
}
func (e *InnerMountError) Unwrap() error { return ErrInnerMount }

// ErrCannotRun marks a permanent failure: the request is invalid or rclone
// cannot be started at all (missing binary, no permission). Retrying cannot
// help; the syncer blocks the pair. Test with errors.Is.
var ErrCannotRun = errors.New("rclonecmd: cannot run rclone")

type permanentError struct{ err error }

func (e *permanentError) Error() string        { return e.err.Error() }
func (e *permanentError) Unwrap() error        { return e.err }
func (e *permanentError) Is(target error) bool { return target == ErrCannotRun }

func permanent(err error) error { return &permanentError{err} }

// Runner runs one rclone bisync at a time per call. It does not schedule,
// retry, link or repair.
type Runner struct {
	RclonePath   string // absolute path to rclone
	RcloneConfig string // absolute path or ""; passed as --config when set
	// InnerMounts lists mount points strictly inside local. nil skips the check (tests).
	InnerMounts func(local string) ([]string, error)
	StopTimeout time.Duration // default 35 s

	verMu   sync.Mutex
	version string // cached by Version
}

// Request describes one bisync run. There is deliberately NO resync/link
// field (invariant I1): this type cannot express a resync.
type Request struct {
	Local            string // absolute local folder
	Dest             string // "remote:path" as one argument, or an absolute local path (tests)
	WorkDir          string // bisync state dir; created 0700 if missing
	TrashRoot        string // the runner creates a unique run dir inside
	FiltersFile      string // must already exist (see WriteFilters)
	MaxDeletePercent int    // 1..99
	// ForceDeletes adds --force for one run past the delete guard (invariant
	// I4). Only an explicit, user-confirmed action may set it.
	ForceDeletes bool
	OnProgress   func(Progress)
}

// Result is the typed result of a run that started.
type Result struct {
	Outcome                  Outcome
	ExitCode                 int // -1 when killed by a signal
	Message                  string
	Copied, Deleted, Renamed int
	Conflicts                []string
	Skipped                  []string
	WouldDelete              []string // DeleteGuard only: files the run would have deleted (best effort, max 50)
	Errors                   []string
	LocalRenamed             []string // "old -> new" local files renamed by ApplyLink, in order
	LinkStateKept            string   // ApplyLink failure only: dir the incomplete bisync files were moved to
	TrashDir                 string   // the run's trash dir (removed again if it stayed empty)
	Duration                 time.Duration
}

// check rejects relative binary and config paths.
func (r *Runner) check() error {
	if !filepath.IsAbs(r.RclonePath) {
		return fmt.Errorf("rclonecmd: RclonePath must be absolute, got %q", r.RclonePath)
	}
	if r.RcloneConfig != "" && !filepath.IsAbs(r.RcloneConfig) {
		return fmt.Errorf("rclonecmd: RcloneConfig must be absolute, got %q", r.RcloneConfig)
	}
	return nil
}

func validate(req Request) error {
	if !filepath.IsAbs(req.Local) {
		return fmt.Errorf("rclonecmd: Local must be an absolute path, got %q", req.Local)
	}
	if fi, err := os.Stat(req.Local); err != nil || !fi.IsDir() {
		return fmt.Errorf("rclonecmd: Local %q is not an existing directory", req.Local)
	}
	if req.Dest == "" || strings.HasPrefix(req.Dest, "-") ||
		(!filepath.IsAbs(req.Dest) && !strings.Contains(req.Dest, ":")) {
		return fmt.Errorf("rclonecmd: Dest must be remote:path or an absolute path, got %q", req.Dest)
	}
	if req.WorkDir == "" || !filepath.IsAbs(req.WorkDir) || req.TrashRoot == "" || !filepath.IsAbs(req.TrashRoot) {
		return errors.New("rclonecmd: WorkDir and TrashRoot must be absolute paths")
	}
	if req.MaxDeletePercent < 1 || req.MaxDeletePercent > 99 {
		return fmt.Errorf("rclonecmd: MaxDeletePercent must be 1..99, got %d", req.MaxDeletePercent)
	}
	if !filepath.IsAbs(req.FiltersFile) {
		return fmt.Errorf("rclonecmd: FiltersFile must be an absolute path, got %q", req.FiltersFile)
	}
	if fi, err := os.Stat(req.FiltersFile); err != nil || fi.IsDir() {
		return fmt.Errorf("rclonecmd: FiltersFile %q must exist before the run", req.FiltersFile)
	}
	return nil
}

// within reports whether a is b or lies inside b (both already resolved).
func within(a, b string) bool {
	rel, err := filepath.Rel(b, a)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// makeTrashDir creates <root>/<UTC timestamp>-<n> with an exclusive mkdir
// (never reusing a directory) and refuses one that overlaps local once
// symlinks are resolved (D-024 item 5).
func makeTrashDir(root, local string) (string, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	stamp := time.Now().UTC().Format("20060102T150405Z")
	var dir string
	for n := 1; ; n++ {
		if n > 10000 {
			return "", errors.New("rclonecmd: cannot create a unique trash dir")
		}
		dir = filepath.Join(root, fmt.Sprintf("%s-%d", stamp, n))
		err := os.Mkdir(dir, 0o700)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	rl, err1 := filepath.EvalSymlinks(local)
	rd, err2 := filepath.EvalSymlinks(dir)
	if err1 != nil || err2 != nil || within(rd, rl) || within(rl, rd) {
		os.Remove(dir)
		return "", fmt.Errorf("rclonecmd: trash dir %q overlaps the local folder %q", dir, local)
	}
	return dir, nil
}

// Sync runs one rclone bisync. It returns an error only when rclone could not
// be run at all or the request is invalid; every run that started returns a Result.
func (r *Runner) Sync(ctx context.Context, req Request) (Result, error) {
	if err := r.check(); err != nil {
		return Result{}, permanent(err)
	}
	if err := validate(req); err != nil {
		return Result{}, permanent(err)
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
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
	if err := os.MkdirAll(req.WorkDir, 0o700); err != nil {
		return Result{}, err
	}
	// The caller holds the pair lock (see ClearStaleLock). A removal error is
	// not fatal: a lock that stays simply ends in LockHeld.
	_, _ = r.ClearStaleLock(req.WorkDir)
	trash, err := makeTrashDir(req.TrashRoot, req.Local)
	if err != nil {
		return Result{}, err
	}
	// Only this one directory is ever removed, and only if empty.
	defer os.Remove(trash)

	return r.execute(ctx, Args(req, trash, r.RcloneConfig), trash, req.OnProgress)
}

// execute runs rclone with args, feeds its log to the classifier and returns
// the typed Result. It is the only place that starts a bisync process.
func (r *Runner) execute(ctx context.Context, args []string, trash string, onProgress func(Progress)) (Result, error) {
	stop := r.StopTimeout
	if stop <= 0 {
		stop = DefaultStopTimeout
	}
	cmd := exec.Command(r.RclonePath, args...)
	cmd.Env = buildEnv(os.Environ())
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return Result{}, err
	}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		err = fmt.Errorf("rclonecmd: starting rclone: %w", err)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) || errors.Is(err, exec.ErrNotFound) {
			err = permanent(err)
		}
		return Result{}, err
	}

	st := newLogState(onProgress)
	var readers sync.WaitGroup
	for _, rd := range []io.Reader{stdout, stderr} {
		readers.Add(1)
		go func() { defer readers.Done(); readLines(rd, st) }()
	}

	// Stop logic: on cancel send SIGTERM, wait up to stop, then kill.
	done := make(chan struct{})
	watcherDone := make(chan bool, 1)
	go func() {
		select {
		case <-ctx.Done():
			_ = terminate(cmd.Process)
			select {
			case <-done:
			case <-time.After(stop):
				_ = cmd.Process.Kill()
				<-done
			}
			watcherDone <- true
		case <-done:
			watcherDone <- false
		}
	}()

	readers.Wait()
	waitErr := cmd.Wait()
	close(done)
	interrupted := <-watcherDone

	exit := 0
	if cmd.ProcessState != nil {
		exit = cmd.ProcessState.ExitCode()
		if wasSignaled(cmd.ProcessState) {
			exit = -1
		}
	} else if waitErr != nil {
		return Result{}, waitErr
	}

	res := Result{ExitCode: exit, TrashDir: trash, Duration: time.Since(start)}
	st.mu.Lock()
	res.Outcome, res.Message = classify(exit, interrupted, st)
	res.Copied, res.Deleted, res.Renamed = st.copied, max(st.deleted, st.statsDeletes), st.renamed
	res.Conflicts, res.Skipped, res.Errors = st.conflicts, st.skipped, st.errors
	if res.Outcome == DeleteGuard {
		res.WouldDelete = st.wouldDelete
	}
	st.mu.Unlock()
	return res, nil
}
