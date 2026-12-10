package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/history"
)

// The check before a folder's first sync (D-049): the comparison with the
// cloud runs as a background job. Each pair has one check queue and one
// worker, so its checks run one after another; a check does not wait for the
// pair to be idle (it only reads, apart from the cloud folder and the markers
// the old preview made too), so it may run while another folder's first sync
// runs. A finished check WAITS in state "checked" until the user posts apply
// with its token (Start) or cancels; only a clean check starts by itself
// (D-052, setting auto_start). Results are in
// memory only; the keys of unfinished checks are written to a small file so a
// restart can say "check again".

const (
	checkQueued  = "check_queued"
	checkRunning = "checking"
	checkDone    = "checked"
	checkPhase   = "check"
	checkAgain   = "check again"

	pendingChecksFile = "pending-checks.json"
)

// quickMinBytes: a quick check is offered above this size (D-049 d); a variable for the tests.
var quickMinBytes int64 = 5 << 30

type checkJob struct {
	key     string
	quick   bool
	existed bool // ~/<key> was there before the check (else the check made it)
	pr      engine.LinkRequest
	m       units.Manager
	ctx     context.Context
	cancel  context.CancelFunc

	// guarded by checkQueue.mu
	state    string
	info     api.CheckInfo
	canceled bool
}

// checkQueue is the per-pair queue of checks. The zero value is ready to use.
type checkQueue struct {
	mu     sync.Mutex
	jobs   []*checkJob       // FIFO; a job stays until it was cancelled, failed or applied
	notes  map[string]string // why the last check per key ended without a result
	dir    string            // where the pending-checks file lives ("" = not persisted)
	worker bool
	closed bool
	wg     sync.WaitGroup
}

// load sets the state dir and turns the keys the last daemon run left behind
// into the note "check again".
func (q *checkQueue) load(dir string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.dir = dir
	b, err := os.ReadFile(filepath.Join(dir, pendingChecksFile))
	if err != nil {
		return
	}
	var keys []string
	if json.Unmarshal(b, &keys) != nil {
		return
	}
	q.notes = map[string]string{}
	for _, k := range keys {
		q.notes[k] = checkAgain
	}
}

// persistLocked writes the keys of the jobs now in the queue. While the daemon
// stops it keeps the file, so the folders still say "check again" afterwards.
func (q *checkQueue) persistLocked() {
	if q.dir == "" || q.closed {
		return
	}
	keys := []string{}
	for _, j := range q.jobs {
		keys = append(keys, j.key)
	}
	if b, err := json.Marshal(keys); err == nil {
		_ = os.WriteFile(filepath.Join(q.dir, pendingChecksFile), b, 0o600)
	}
}

func (q *checkQueue) findLocked(key string) *checkJob {
	for _, j := range q.jobs {
		if j.key == key {
			return j
		}
	}
	return nil
}

func (q *checkQueue) has(key string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.findLocked(key) != nil
}

// busyLabel is the folder of the first check that is queued or running, "" if none.
func (q *checkQueue) busyLabel() (string, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.jobs {
		if j.state != checkDone {
			return linkLabel(j.key), true
		}
	}
	return "", false
}

// add queues j; start reports whether a worker has to be started.
func (q *checkQueue) add(j *checkJob) (start bool, err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	switch {
	case q.closed:
		return false, fmt.Errorf("%w: CloudFerry is stopping", api.ErrUnavailable)
	case q.findLocked(j.key) != nil:
		return false, conflictErr("%s is already being checked; cancel it first", linkLabel(j.key))
	}
	j.state = checkQueued
	j.info = api.CheckInfo{Mode: modeName(j.quick), Total: -1}
	delete(q.notes, j.key)
	q.jobs = append(q.jobs, j)
	q.renumberLocked()
	q.persistLocked()
	if !q.worker {
		q.worker = true
		q.wg.Add(1)
		return true, nil
	}
	return false, nil
}

func modeName(quick bool) string {
	if quick {
		return "quick"
	}
	return "full"
}

// renumberLocked sets queue_pos of the waiting checks (1 = next).
func (q *checkQueue) renumberLocked() {
	pos := 0
	for _, j := range q.jobs {
		if j.state == checkQueued {
			pos++
			j.info.QueuePos = pos
		} else {
			j.info.QueuePos = 0
		}
	}
}

// next hands the first waiting check to the worker; nil (and the worker ends) if none is left.
func (q *checkQueue) next() *checkJob {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.jobs {
		if j.state == checkQueued {
			j.state = checkRunning
			q.renumberLocked()
			return j
		}
	}
	q.worker = false
	return nil
}

func (q *checkQueue) setCount(j *checkJob, p engine.CheckProgress) {
	q.mu.Lock()
	j.info.Checked, j.info.Total, j.info.File = p.Checked, p.Total, p.File
	q.mu.Unlock()
}

func (q *checkQueue) removeLocked(j *checkJob) {
	for i, o := range q.jobs {
		if o == j {
			q.jobs = append(q.jobs[:i:i], q.jobs[i+1:]...)
			break
		}
	}
	q.renumberLocked()
	q.persistLocked()
}

// done records the result: the job waits as "checked". It reports false if the
// user cancelled meanwhile (the job is then ended by the worker).
func (q *checkQueue) done(j *checkJob, res api.LinkPreview) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if j.canceled {
		return false
	}
	j.state = checkDone
	j.info.Result, j.info.File, j.info.QueuePos = &res, "", 0
	j.info.Checked = max(j.info.Checked, 0)
	j.info.Total = max(j.info.Total, j.info.Checked)
	return true
}

// finish removes j and records note ("" for none).
func (q *checkQueue) finish(j *checkJob, note string) {
	q.mu.Lock()
	q.removeLocked(j)
	q.setNoteLocked(j.key, note)
	q.mu.Unlock()
	j.cancel()
}

func (q *checkQueue) setNoteLocked(key, note string) {
	if q.notes == nil {
		q.notes = map[string]string{}
	}
	if note == "" {
		delete(q.notes, key)
	} else {
		q.notes[key] = note
	}
}

func (q *checkQueue) wasCanceled(j *checkJob) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return j.canceled
}

// stop is the cancel: a waiting or finished check is dropped at once; a
// running one gets its context cancelled and the worker ends it. It reports
// the check (nil if none) and whether it was dropped here (else the worker
// ends it).
func (q *checkQueue) stop(key string) (j *checkJob, dropped bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if j = q.findLocked(key); j == nil {
		return nil, false
	}
	j.canceled = true
	if j.state != checkRunning {
		q.removeLocked(j)
		q.setNoteLocked(key, stoppedByUser)
		dropped = true
	}
	j.cancel()
	return j, dropped
}

// applyAllowed refuses the Start of a folder whose check has not finished.
func (q *checkQueue) applyAllowed(key string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if j := q.findLocked(key); j != nil && j.state != checkDone {
		return conflictErr("%s is still being checked; wait until the check is done", linkLabel(key))
	}
	return nil
}

// consume drops the finished check of key: the user pressed Start and its first sync is queued.
func (q *checkQueue) consume(key string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if j := q.findLocked(key); j != nil && j.state == checkDone {
		q.removeLocked(j)
		j.cancel()
	}
}

// wait blocks until the worker has ended; the daemon calls it after its
// context ended, so a running check is being stopped. Checks that wait for the
// user are dropped (their results are in memory only).
func (q *checkQueue) wait() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.wg.Wait()
}

type checkView struct {
	state, note string
	info        *api.CheckInfo
}

// snapshot copies the queue's view of every key. Take it before the link
// queue's snapshot (see decorate).
func (q *checkQueue) snapshot() map[string]checkView {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := map[string]checkView{}
	for k, n := range q.notes {
		out[k] = checkView{note: n}
	}
	for _, j := range q.jobs {
		c := j.info
		out[j.key] = checkView{state: j.state, info: &c}
	}
	return out
}

// activeLabel names a folder whose check or first sync is queued or running
// ("" if none): signing in again must wait for it (D-049 f).
func (d *pairDaemon) activeLabel() string {
	if l, ok := d.checks.busyLabel(); ok {
		return l
	}
	return d.links.activeLabel()
}

// activeLabel is the folder of the first link that is queued or running.
func (q *linkQueue) activeLabel() string {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.jobs) == 0 {
		return ""
	}
	return linkLabel(q.jobs[0].key)
}

// busyErr refuses switching key on again or off while it is checked or set up.
func (d *pairDaemon) busyErr(key string) error {
	if d.checks.has(key) || d.links.has(key) {
		return conflictErr("wait until %s is done or cancel it", linkLabel(key))
	}
	return nil
}

func (q *linkQueue) has(key string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.find(key) != nil
}

// alreadyOn refuses a folder that is switched on already.
func alreadyOn(pr engine.LinkRequest, key string) error {
	st, err := (units.Store{Dir: pr.WorkDir}).Load()
	if err != nil {
		return nil
	}
	on := st.Root.On
	if key != "" {
		on = false
		for _, u := range st.Units {
			if u.Folder == key && u.On {
				on = true
			}
		}
	}
	if on {
		return conflictErr("%s is already switched on", linkLabel(key))
	}
	return nil
}

// queueCheck validates and queues the check of key ("" = the files directly in
// the home folder); it returns at once.
func (b *daemonBackend) queueCheck(ctx context.Context, d *pairDaemon, pr engine.LinkRequest, m *units.Manager, key string, req api.CheckRequest) error {
	var quick bool
	switch req.Mode {
	case "", "full":
	case "quick":
		quick = true
	default:
		return badRequest(`mode must be "full" or "quick"`)
	}
	if err := d.cloudChangeErr(); err != nil {
		return err
	}
	if err := d.busyErr(key); err != nil {
		return err
	}
	if err := alreadyOn(pr, key); err != nil {
		return err
	}
	home := b.onb.a.env.Dirs.Home
	existed := true
	if key != "" {
		_, lerr := os.Lstat(filepath.Join(home, key))
		existed = lerr == nil
		if quick && !b.quickOffered(ctx, d, m, pr, key) {
			return conflictErr("a quick check is only offered for folders over 5 GB that exist on this computer and in the cloud; use the full check")
		}
	} else if quick {
		return conflictErr("a quick check is not offered for the files directly in your home folder")
	}
	jctx, cancel := context.WithCancel(b.onb.ctx)
	j := &checkJob{key: key, quick: quick, existed: existed, pr: pr, m: *m, ctx: jctx, cancel: cancel}
	d.links.forget(key) // an older preview's token must not be applied during or after this check
	start, err := d.checks.add(j)
	if err != nil {
		cancel()
		return err
	}
	if start {
		go b.checkWorker(d)
	}
	b.publishState(d)
	return nil
}

func (b *daemonBackend) checkWorker(d *pairDaemon) {
	q := &d.checks
	defer q.wg.Done()
	for {
		j := q.next()
		if j == nil {
			return
		}
		b.publishState(d)
		b.runCheckJob(d, j)
	}
}

// runCheckJob runs one check and records how it ended: "checked" with the
// result, or off with a note (the real reason after a failure).
func (b *daemonBackend) runCheckJob(d *pairDaemon, j *checkJob) {
	q := &d.checks
	name := d.pair.Name
	var last time.Time
	pr := j.pr
	pr.Quick = j.quick
	pr.OnCheck = func(p engine.CheckProgress) {
		q.setCount(j, p)
		if b.hub != nil && time.Since(last) >= 250*time.Millisecond { // a combined line per file: do not flood
			last = time.Now()
			b.hub.Publish(name, "progress", api.ProgressData{Transfers: p.Checked, File: p.File, Folder: j.key, Phase: checkPhase})
		}
	}
	m := j.m
	var pv engine.Preview
	var err error
	if j.key == "" {
		pv, err = m.RootPreview(j.ctx, pr)
	} else {
		pv, err = m.HomePreview(j.ctx, pr, j.key)
	}
	if err == nil {
		local, remote := pr.Local, ""
		if j.key != "" {
			local, remote = filepath.Join(b.onb.a.env.Dirs.Home, j.key), dest(d.pairSnap())+"/"+j.key
		}
		res := apiPreview(d.pairSnap(), local, pv)
		if remote != "" {
			res.Remote = remote
		}
		if q.done(j, res) {
			d.links.rememberCheck(j.key, pv.Token, j.quick)
			b.finishedCheck(d, j, res)
			return
		}
		err = context.Canceled
	}
	var note string
	signIn := authFailureOf(err)
	switch {
	case q.wasCanceled(j):
		note = stoppedByUser
	case b.onb.ctx.Err() != nil:
		note = stoppedByShutdown
	case signIn != nil: // FR-44: the sign-in notification covers it
		note = b.stopForSignIn(d, signIn)
		b.sink.reportCheckFailure(name, j.key, err)
		if b.hub != nil {
			b.hub.Publish(name, "error", api.ErrorData{Message: note})
		}
	default:
		note = fmt.Sprintf("the check failed: %v. Nothing was uploaded, downloaded, renamed or deleted", err)
		b.sink.reportCheckFailure(name, j.key, err)
		if b.hub != nil {
			b.hub.Publish(name, "error", api.ErrorData{Message: note})
		}
		b.onb.rules.onStopped(name, j.key, err.Error())
	}
	q.finish(j, note)
	if j.key != "" && !j.existed {
		m.AbandonCheck(j.key)
	}
	d.dirs.bump()
	b.publishState(d)
}

// autoStart reports whether a clean check starts the first sync by itself (D-052).
func (b *daemonBackend) autoStart() bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.cfg != nil && b.cfg.Daemon.AutoStart
}

// finishedCheck runs after a check has its result. A clean check starts the
// first sync through enqueueLink, the very path of the user's Start: the token
// check, the idle wait (I5), the delete guard and the locks all apply, and a
// check that was cancelled or dropped meanwhile has no token left, so it does
// not start. Anything else waits for the user's Start.
func (b *daemonBackend) finishedCheck(d *pairDaemon, j *checkJob, res api.LinkPreview) {
	name, reason := d.pair.Name, ""
	if b.autoStart() {
		mode := modeName(j.quick)
		if res.Clean(mode) {
			if err := b.enqueueLink(d, j.pr, &j.m, j.key, res.Token); err == nil {
				if b.sink != nil {
					b.sink.store(history.Entry{Time: time.Now(), Pair: name, Kind: history.KindSync, Op: "auto-start", Path: j.key,
						Message: fmt.Sprintf("%s was checked (%d to upload, %d to download) and started syncing by itself", linkLabel(j.key), res.UploadCount, res.DownloadCount)})
				}
				b.onb.rules.onAutoStarted(name, j.key)
				return
			}
			// refused (cancelled meanwhile, already being set up, ...): it waits like any check
		} else {
			reason = res.Reason(mode)
		}
	}
	b.onb.rules.onCheckDone(name, j.key, reason)
	b.publishState(d)
}

// HomeFolderCheck queues the background check of a home folder (D-049).
func (b *daemonBackend) HomeFolderCheck(ctx context.Context, name, folder string, req api.CheckRequest) (api.Pair, error) {
	d, pr, m, _, err := b.foldersTarget(name)
	if err != nil {
		return api.Pair{}, err
	}
	if err := b.queueCheck(ctx, d, pr, m, folder, req); err != nil {
		return api.Pair{}, err
	}
	return b.pair(d), nil
}

// HomeFilesCheck queues the background check of the files directly in the home folder.
func (b *daemonBackend) HomeFilesCheck(ctx context.Context, name string, req api.CheckRequest) (api.Pair, error) {
	d, pr, m, err := b.homeFilesTarget(name)
	if err != nil {
		return api.Pair{}, err
	}
	if err := b.queueCheck(ctx, d, pr, m, "", req); err != nil {
		return api.Pair{}, err
	}
	return b.pair(d), nil
}

// quickOffered: the folder exists on both sides and is over 5 GB on either
// (the local size is the cached count; the cloud size is counted in the
// background; an unknown size does not offer it).
func (b *daemonBackend) quickOffered(ctx context.Context, d *pairDaemon, m *units.Manager, pr engine.LinkRequest, folder string) bool {
	if !d.pair.HomeMode || m.Lister == nil {
		return false
	}
	home := b.onb.a.env.Dirs.Home
	if fi, err := os.Lstat(filepath.Join(home, folder)); err != nil || !fi.IsDir() {
		return false
	}
	mc := *m
	mc.Lister = cachedLister{c: &d.dirs, attempt: func() time.Time { return d.s.Status().LastAttempt }, inner: m.Lister, listed: func() { b.signInWorks(d) }}
	names, err := mc.Lister.ListDirs(ctx, pr.Dest)
	if err != nil {
		return false
	}
	found := false
	for _, n := range names {
		found = found || n == folder
	}
	return found && b.bigEnough(home, folder, dest(d.pairSnap()))
}

// bigEnough reports whether the local or the cloud size of folder is over quickMinBytes.
func (b *daemonBackend) bigEnough(home, folder, cloudDest string) bool {
	return b.sizeOf(filepath.Join(home, folder)) > quickMinBytes || b.cloudSizeOf(cloudDest+"/"+folder) > quickMinBytes
}
