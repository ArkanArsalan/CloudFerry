package rclonecmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

// DefaultStopTimeout is how long rclone gets after SIGTERM before it is
// killed (D-028: rclone needs about 31 s to stop gracefully).
const DefaultStopTimeout = 35 * time.Second

type permanentError struct{ err error }

func (e *permanentError) Error() string        { return e.err.Error() }
func (e *permanentError) Unwrap() error        { return e.err }
func (e *permanentError) Is(target error) bool { return target == engine.ErrCannotRun }

var _ engine.Engine = (*Runner)(nil)

func permanent(err error) error { return &permanentError{err} }

// startError is err of starting rclone: retrying cannot help when the program
// is missing or may not be run.
func startError(err error) error {
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) || errors.Is(err, exec.ErrNotFound) {
		return permanent(err)
	}
	return err
}

// Runner is the rclone implementation of engine.Engine. It runs one rclone bisync at a time per call. It does not schedule,
// retry, link or repair.
type Runner struct {
	RclonePath   string // absolute path to rclone
	RcloneConfig string // absolute path or ""; passed as --config when set
	// PasswordCommand is the --password-command value, set only in own-config
	// mode (D-035): rclone runs it to read the config key from the credential
	// store. It is passed to every rclone call on that config; for a config
	// that is not encrypted rclone never runs it. "" in advanced mode.
	PasswordCommand string
	// InnerMounts lists mount points strictly inside local. nil skips the check (tests).
	InnerMounts func(local string) ([]string, error)
	// Shortcuts names the hidden shortcuts of Windows that lie directly in local.
	// nil: the system has none.
	Shortcuts func(local string) ([]string, error)
	// DuplicatePlace names the cloud folder of dest in the message about two
	// items with one name. "" means that cloud cannot hold them, so rclone's
	// duplicate lines change nothing there. nil: every duplicate stops.
	DuplicatePlace func(dest string) string
	// FoldsCapitals reports whether the cloud of dest takes two names that
	// differ only in capitals for one where rclone does not say so. nil: rclone
	// knows of every one.
	FoldsCapitals func(dest string) bool
	StopTimeout   time.Duration // default 35 s
	// afterCheck is what tests do between the checks of a run or link and bisync.
	afterCheck func()

	verMu   sync.Mutex
	version string // cached by Version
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

func (r *Runner) duplicatePlace(dest string) string {
	if r.DuplicatePlace == nil {
		return anyCloudFolder
	}
	return r.DuplicatePlace(dest)
}

// duplicateError is the error for two items with one name in rclone's JSON log
// of a call on dest, nil if there are none or its cloud cannot have them.
func (r *Runner) duplicateError(dest, log string) error {
	st := newLogState(nil)
	st.cloudFolder = r.duplicatePlace(dest)
	for _, line := range strings.Split(log, "\n") {
		st.add(line)
	}
	if st.cloudFolder == "" || st.first[sigDuplicate] == 0 {
		return nil
	}
	return errors.New(st.duplicateMessage())
}

func validate(req engine.Request) error {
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
func makeTrashDir(root, local string) (string, error) { return makeTrashDirIn(root, local, false) }

// makeTrashDirIn is makeTrashDir; with trashMayBeInside (the root unit of a
// home mode pair, TopLevelOnly) the trash may lie inside local, because it is
// a hidden entry that the filters exclude.
func makeTrashDirIn(root, local string, trashMayBeInside bool) (string, error) {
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
	if err1 != nil || err2 != nil || (within(rd, rl) && !trashMayBeInside) || within(rl, rd) {
		os.Remove(dir)
		return "", fmt.Errorf("rclonecmd: trash dir %q overlaps the local folder %q", dir, local)
	}
	return dir, nil
}

// Stop asks a process started by StartStoppable to end by itself, the way the
// runner stops rclone.
func Stop(p *os.Process) error { return terminate(p) }

// Sync runs one rclone bisync. It returns an error only when rclone could not
// be run at all or the request is invalid; every run that started returns an engine.Result.
func (r *Runner) Sync(ctx context.Context, req engine.Request) (engine.Result, error) {
	if err := r.check(); err != nil {
		return engine.Result{}, permanent(err)
	}
	if err := validate(req); err != nil {
		return engine.Result{}, permanent(err)
	}
	if err := ctx.Err(); err != nil {
		return engine.Result{}, err
	}
	if !req.TopLevelOnly {
		if err := r.checkMounts(req.Local, req.FiltersFile); err != nil {
			return engine.Result{}, err
		}
	}
	if err := os.MkdirAll(req.WorkDir, 0o700); err != nil {
		return engine.Result{}, err
	}
	// The caller holds the pair lock (see ClearStaleLock). A removal error is
	// not fatal: a lock that stays simply ends in LockHeld.
	_, _ = r.ClearStaleLock(req.WorkDir)
	var more []string
	var checked map[string][]string // see listedAs
	var skipped []string            // see nameReport.skipped
	if engine.CaseBlind {
		args, listed, passed, done, stop, err := r.checkBeforeRun(ctx, req)
		if err != nil {
			return engine.Result{}, err
		} else if stop != nil {
			return *stop, nil
		}
		defer done()
		more, checked, skipped = args, listed, passed
		if r.afterCheck != nil {
			r.afterCheck()
		}
		// The listings of the check take long, and rclone writes through a
		// junction that it does not list: look again for one made meanwhile.
		if !req.TopLevelOnly {
			if err := r.checkMounts(req.Local, req.FiltersFile); err != nil {
				return engine.Result{}, err
			}
		}
	}
	trash, err := makeTrashDirIn(req.TrashRoot, req.Local, req.TopLevelOnly)
	if err != nil {
		return engine.Result{}, err
	}
	// Only this one directory is ever removed, and only if empty.
	defer os.Remove(trash)

	// D-045 a: fewer than DeleteFloor deletes never trip the guard.
	req.MaxDeletePercent = effectiveMaxDelete(req.WorkDir, req.MaxDeletePercent)
	res, err := r.execute(ctx, append(Args(req, trash, r.RcloneConfig), more...), false, checked, req.Dest, trash, req.OnProgress)
	if err == nil {
		r.trashLosers(req, &res)
		switch {
		case res.Outcome == engine.OK:
			_ = os.Remove(filepath.Join(req.WorkDir, heldName))
		case res.InUse:
			r.afterHeld(ctx, req.WorkDir, &res)
		}
	}
	addSkipped(&res, skipped)
	reportLeftOut(req.FiltersFile, &res)
	return res, err
}

// checkBeforeRun looks at what Windows would make of a run before bisync
// starts: names it cannot keep apart, and files that another program holds
// open. stop is the result of a run that must not start, nil otherwise; args and
// done are those of gapArgs, skipped its nameReport.skipped. checked, the
// spellings of both sides (listedAs), is given where no rule of gapArgs leaves
// another spelling out.
func (r *Runner) checkBeforeRun(ctx context.Context, req engine.Request) (args []string, checked map[string][]string, skipped []string, done func(), stop *engine.Result, err error) {
	list, _, stop, err := r.listNames(ctx, req.Dest, req.FiltersFile)
	if stop != nil || err != nil {
		return nil, nil, nil, nil, stop, err
	}
	names, stop, err := checkNames(req.Local, req.FiltersFile, list, engine.CarriesOn)
	if stop != nil || err != nil {
		return nil, nil, nil, nil, stop, err
	}
	names.dest = req.Dest
	if err := respell(req.WorkDir, names.both); err != nil {
		slog.Warn("cannot rewrite the sync records after a change of capitals", "error", err)
		return nil, nil, nil, nil, &engine.Result{Outcome: engine.Retryable, ExitCode: -1, Message: "cannot update the sync records after a change of capitals, so nothing was synced: " + err.Error()}, nil
	}
	if held := heldFiles(req.Local, req.WorkDir, list); len(held) > 0 {
		return nil, nil, nil, nil, &engine.Result{Outcome: engine.Retryable, ExitCode: -1, Message: heldMessage(held, nothingSynced, triesAgain), InUse: true}, nil
	}
	args, here, done, stop, err := r.gapArgs(ctx, req.Local, req.FiltersFile, &names)
	if stop != nil || err != nil {
		return nil, nil, nil, nil, stop, err
	}
	if spelledApart(here, names.cloud) {
		done()
		return nil, nil, nil, nil, &engine.Result{Outcome: engine.DuplicateNames, ExitCode: -1, Message: appearedInSync, Recheck: true}, nil
	}
	if names.folds {
		checked = listedAs(here, names.cloud)
	}
	return args, checked, names.skipped, done, nil, nil
}

// foldsCapitals reports whether the cloud of dest takes two names that differ
// only in capitals for one: one that FoldsCapitals knows, or one that rclone
// says so of, as a remote of the user's own may be. stop is as that of listNames.
func (r *Runner) foldsCapitals(ctx context.Context, dest string) (folds bool, stop *engine.Result, err error) {
	if r.FoldsCapitals != nil && r.FoldsCapitals(dest) {
		return true, nil, nil
	}
	out, errOut, exit, err := r.rcloneRun(ctx, "backend", "features", "--use-json-log", dest)
	if err != nil {
		return false, nil, startError(err)
	}
	if exit != 0 {
		return false, listStop(exit, errOut), nil
	}
	var about struct {
		Features struct{ CaseInsensitive bool }
	}
	if err := json.Unmarshal([]byte(out), &about); err != nil {
		return false, nil, fmt.Errorf("rclonecmd: reading what the cloud does with capitals: %w", err)
	}
	return about.Features.CaseInsensitive, nil, nil
}

// withKey adds --password-command to the arguments of a call on the own config.
func (r *Runner) withKey(args []string) []string {
	if r.PasswordCommand == "" || r.RcloneConfig == "" {
		return args
	}
	return append(args[:len(args):len(args)], "--password-command", r.PasswordCommand)
}

// Crypt returns the config encryption helper for this runner's own config.
func (r *Runner) Crypt(store platform.Secrets) ConfigCrypt {
	return ConfigCrypt{RclonePath: r.RclonePath, Config: r.RcloneConfig, PassCmd: r.PasswordCommand, Store: store}
}

// execute runs rclone with args, feeds its log to the classifier and returns
// the typed engine.Result. It is the only place that starts a bisync process.
func (r *Runner) execute(ctx context.Context, args []string, resync bool, checked map[string][]string, dest, trash string, onProgress func(engine.Progress)) (engine.Result, error) {
	stop := r.StopTimeout
	if stop <= 0 {
		stop = DefaultStopTimeout
	}
	cmd := exec.Command(r.RclonePath, r.withKey(args)...)
	cmd.Env = buildEnv(os.Environ())
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return engine.Result{}, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return engine.Result{}, err
	}
	start := time.Now()
	if err := startChild(cmd); err != nil {
		return engine.Result{}, startError(fmt.Errorf("rclonecmd: starting rclone: %w", err))
	}

	st := newLogState(onProgress)
	st.resync = resync
	var appeared atomic.Bool // a second spelling, seen by rclone itself
	stopAppeared := func() { appeared.Store(true); _ = cmd.Process.Kill() }
	if slices.Contains(args, ignoreCapitals) {
		// The check saw no two items of one name, so one has just appeared. rclone
		// is still listing: it is killed before it writes anything.
		st.onDuplicate = stopAppeared
	} else {
		st.renames.checked = checked // rclone pairs no spellings
	}
	if engine.CaseBlind && !resync {
		// The check saw every name spelled alike, so a new spelling has just
		// appeared too. A resync copies down first and has no such list.
		st.onOverwrite = stopAppeared
	}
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
		return engine.Result{}, waitErr
	}

	res := engine.Result{ExitCode: exit, TrashDir: trash, Duration: time.Since(start)}
	st.mu.Lock()
	if st.cloudFolder = r.duplicatePlace(dest); st.cloudFolder == "" {
		st.first[sigDuplicate] = 0
	}
	res.Outcome, res.Message = classify(exit, interrupted, st)
	res.Copied, res.Deleted, res.Renamed = st.copied, max(st.deleted, st.statsDeletes), st.renamed
	res.Conflicts, res.Skipped, res.Errors = st.conflicts, st.skipped, st.errors
	res.ErrorPaths = st.errPaths
	// A run that failed for another reason as well keeps its outcome and message.
	res.InUse = st.first[sigInUse] > 0 && !st.otherError
	if res.Outcome == engine.DeleteGuard {
		res.WouldDelete = st.wouldDelete
	}
	res.Transfers = st.result()
	if appeared.Load() {
		res.Outcome, res.Message, res.Recheck = engine.DuplicateNames, appearedInSync, true
		if resync {
			res.Message = appearedInLink
		}
	}
	if res.Outcome != engine.OK {
		res.Log = slices.Clone(st.log)
	}
	st.mu.Unlock()
	return res, nil
}
