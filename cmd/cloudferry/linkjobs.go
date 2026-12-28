package main

import (
	"context"
	"fmt"
	"sync"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
)

// The first link of a home folder is a background job (FR-10, D-048): the
// apply call queues it and returns at once. Each pair has one queue and one
// worker, so its links run one after another, and every link runs inside
// Syncer.RunIdle (invariant I5): it never overlaps a normal sync or another
// link of the pair. A cancel stops rclone with SIGTERM; nothing is deleted.

const (
	linkQueued  = "queued"
	linkLinking = "linking"
	linkPhase   = "link"

	stoppedByUser     = "stopped by you; nothing was deleted; switching it on again continues safely"
	stoppedByShutdown = "stopped because CloudFerry was stopped; nothing was deleted; switching it on again continues safely"
)

// linkJob is one queued or running first link. key is the home folder name,
// "" for the files directly in the home folder. Fields after mu's comment are
// guarded by linkQueue.mu.
type linkJob struct {
	key, token string
	pr         engine.LinkRequest
	m          units.Manager
	ctx        context.Context
	cancel     context.CancelFunc

	state    string
	progress *api.ProgressData
	taken    bool // the worker has it (waiting for the pair to be idle, or running)
	canceled bool // the user asked to stop it
}

// linkQueue is the per-pair queue. The zero value is ready to use.
type linkQueue struct {
	mu     sync.Mutex
	jobs   []*linkJob        // FIFO; a job stays until it has ended
	notes  map[string]string // why the last attempt per key ended without "on"; cleared by the next attempt
	tokens map[string]string // the token of the last preview or check per key
	quick  map[string]bool   // whether that check was a quick one: apply must compare the same way
	worker bool              // a worker goroutine is running
	closed bool              // the daemon is stopping: no new job
	wg     sync.WaitGroup
}

func (q *linkQueue) find(key string) *linkJob {
	for _, j := range q.jobs {
		if j.key == key {
			return j
		}
	}
	return nil
}

// rememberToken records the token of the preview just shown for key.
func (q *linkQueue) rememberToken(key, token string) { q.rememberCheck(key, token, false) }

// rememberCheck records the token of the check just finished for key and
// whether it was a quick one.
func (q *linkQueue) rememberCheck(key, token string, quick bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.tokens == nil {
		q.tokens, q.quick = map[string]string{}, map[string]bool{}
	}
	q.tokens[key], q.quick[key] = token, quick
}

// forget drops the remembered token and the note of key (a new check starts).
func (q *linkQueue) forget(key string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.tokens, key)
	delete(q.quick, key)
	delete(q.notes, key)
}

// add queues j if its token is the one of the last preview of the key and no
// job for the key exists. It reports whether a worker has to be started.
func (q *linkQueue) add(j *linkJob) (start bool, err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	switch {
	case q.closed:
		return false, fmt.Errorf("%w: CloudFerry is stopping", api.ErrUnavailable)
	case q.tokens[j.key] == "" || q.tokens[j.key] != j.token:
		return false, conflictErr("the preview is not the last one shown for %s (or CloudFerry was restarted); preview again. Nothing was changed", linkLabel(j.key))
	case q.find(j.key) != nil:
		return false, conflictErr("%s is already being set up", linkLabel(j.key))
	}
	j.state = linkQueued
	j.pr.Quick = q.quick[j.key]
	delete(q.notes, j.key)
	q.jobs = append(q.jobs, j)
	if !q.worker {
		q.worker = true
		q.wg.Add(1)
		return true, nil
	}
	return false, nil
}

// next hands the first job to the worker; nil (and the worker ends) if none is left.
func (q *linkQueue) next() *linkJob {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.jobs) == 0 {
		q.worker = false
		return nil
	}
	j := q.jobs[0]
	j.taken = true
	return j
}

func (q *linkQueue) setState(j *linkJob, state string) {
	q.mu.Lock()
	j.state = state
	q.mu.Unlock()
}

func (q *linkQueue) setProgress(j *linkJob, p api.ProgressData) {
	q.mu.Lock()
	j.progress = &p
	q.mu.Unlock()
}

func (q *linkQueue) wasCanceled(j *linkJob) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return j.canceled
}

// finish removes j; note ("" after a success) is what the folder shows next.
func (q *linkQueue) finish(j *linkJob, note string) {
	q.mu.Lock()
	for i, o := range q.jobs {
		if o == j {
			q.jobs = append(q.jobs[:i:i], q.jobs[i+1:]...)
			break
		}
	}
	q.setNoteLocked(j.key, note)
	delete(q.tokens, j.key) // a used or dead preview must not be applied again
	delete(q.quick, j.key)
	q.mu.Unlock()
	j.cancel()
}

func (q *linkQueue) setNoteLocked(key, note string) {
	if q.notes == nil {
		q.notes = map[string]string{}
	}
	if note == "" {
		delete(q.notes, key)
	} else {
		q.notes[key] = note
	}
}

// stop is the cancel: a queued job (the worker has not taken it) is dropped
// at once; a taken one gets its context cancelled, which stops rclone, and
// the worker ends it. It reports whether there was a job.
func (q *linkQueue) stop(key string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	j := q.find(key)
	if j == nil {
		return false
	}
	j.canceled = true
	if !j.taken {
		for i, o := range q.jobs {
			if o == j {
				q.jobs = append(q.jobs[:i:i], q.jobs[i+1:]...)
				break
			}
		}
		q.setNoteLocked(key, stoppedByUser)
	}
	j.cancel()
	return true
}

// wait blocks until the worker has ended; no job is accepted afterwards. The
// daemon calls it after its context ended, so every job is being stopped.
func (q *linkQueue) wait() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.wg.Wait()
}

// summary is the text for the pair while a link is queued or runs, "" if none.
func (q *linkQueue) summary() string {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.jobs) == 0 {
		return ""
	}
	j := q.jobs[0]
	for _, o := range q.jobs {
		if o.state == linkLinking {
			j = o
		}
	}
	return fmt.Sprintf("Setting up %s (first sync); other changes wait until it is done", linkLabel(j.key))
}

func linkLabel(key string) string {
	if key == "" {
		return "the files in your home folder"
	}
	return key
}

// linkView is what the folder list shows for one key: the job's state and
// progress, or the note of its last attempt.
type linkView struct {
	state, note string
	progress    *api.ProgressData
}

// snapshot copies the queue's view of every key. It must be taken BEFORE the
// store is read for a list: a job that ends in between then still shows as
// running instead of as "off" (its "on" is saved before it leaves the queue).
func (q *linkQueue) snapshot() map[string]linkView {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := map[string]linkView{}
	for k, n := range q.notes {
		out[k] = linkView{note: n}
	}
	for _, j := range q.jobs {
		v := linkView{state: j.state}
		if j.progress != nil {
			c := *j.progress
			v.progress = &c
		}
		out[j.key] = v
	}
	return out
}

// decorate puts a snapshot of the link queue and of the check queue into a
// home folder list. A link wins over a check (apply queues the link before it
// drops the check, so a folder never shows neither).
func decorate(l *api.HomeFolderList, snap map[string]linkView, checks map[string]checkView) {
	for i := range l.Folders {
		f := &l.Folders[i]
		v, c := snap[f.Name], checks[f.Name]
		switch {
		case v.state != "":
			f.State, f.Progress, f.Reason, f.Note = v.state, v.progress, "", ""
		case c.state != "":
			f.State, f.Check, f.Reason, f.Note = c.state, c.info, "", ""
		case f.State == "off" && (c.note != "" || v.note != ""):
			f.Note = c.note
			if f.Note == "" {
				f.Note = v.note
			}
		}
	}
	if r := l.RootFiles; r != nil {
		v, c := snap[""], checks[""]
		switch {
		case v.state != "":
			r.State, r.Progress = v.state, v.progress
		case c.state != "":
			r.State, r.Check = c.state, c.info
		case r.State == "off" && (c.note != "" || v.note != ""):
			r.Note = c.note
			if r.Note == "" {
				r.Note = v.note
			}
		}
	}
}

// publishState sends the pair's state as a "state" event.
func (b *daemonBackend) publishState(d *pairDaemon) {
	if b.hub == nil {
		return
	}
	p := pairOf(d)
	p.Normalize()
	b.hub.Publish(d.pair.Name, "state", p)
}

// enqueueLink validates and queues a first link; it returns at once.
func (b *daemonBackend) enqueueLink(d *pairDaemon, pr engine.LinkRequest, m *units.Manager, key, token string) error {
	if err := d.cloudChangeErr(); err != nil {
		return err
	}
	if err := d.checks.applyAllowed(key); err != nil {
		return err
	}
	// The same rule as before a check: a folder counts as on only by its own
	// unit (the root-files unit being on must not block a folder's Start).
	if err := alreadyOn(pr, key); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(b.onb.ctx)
	j := &linkJob{key: key, token: token, pr: pr, m: *m, ctx: ctx, cancel: cancel}
	start, err := d.links.add(j)
	if err != nil {
		cancel()
		return err
	}
	d.checks.consume(key) // the user's Start: the check is done with
	if start {
		go b.linkWorker(d)
	}
	b.publishState(d)
	return nil
}

// linkWorker runs the pair's queued links, first in first out, one at a time.
func (b *daemonBackend) linkWorker(d *pairDaemon) {
	q := &d.links
	defer q.wg.Done()
	for {
		j := q.next()
		if j == nil {
			return
		}
		b.runLinkJob(d, j)
	}
}

// runLinkJob runs one first link while no sync can run (RunIdle, I5) and
// records how it ended: "on" after a success; otherwise the folder stays off
// with a note. Never a hard reason: the user can switch it on again.
func (b *daemonBackend) runLinkJob(d *pairDaemon, j *linkJob) {
	q := &d.links
	var lerr error
	err := d.s.RunIdle(j.ctx, func() error {
		if lerr = j.ctx.Err(); lerr != nil {
			return nil // stopped before it began
		}
		q.setState(j, linkLinking)
		b.publishState(d)
		m := j.m
		m.LinkProgress = func(p engine.Progress) {
			pd := api.ProgressData{Bytes: p.Bytes, TotalBytes: p.TotalBytes, Transfers: p.Transfers, File: p.CurrentFile, Folder: j.key, Phase: linkPhase}
			q.setProgress(j, pd)
			if b.hub != nil {
				b.hub.Publish(d.pair.Name, "progress", pd)
			}
		}
		var lres engine.Result
		if j.key == "" {
			lres, lerr = m.RootApply(j.ctx, j.pr, j.token)
		} else {
			lres, lerr = m.HomeApply(j.ctx, j.pr, j.key, j.token)
		}
		b.noteReplaced(d.pair.Name, j.key, lres) // lres names a replaced file only if it was replaced
		return nil
	})
	if err != nil { // the wait for the pair ended: the job was stopped before it began
		lerr = err
	}
	var note string
	signIn := authFailureOf(lerr)
	switch {
	case lerr == nil:
	case q.wasCanceled(j):
		note = stoppedByUser
	case b.onb.ctx.Err() != nil:
		note = stoppedByShutdown
	case signIn != nil: // FR-44: the sign-in notification covers it
		note = b.stopForSignIn(d, signIn)
		b.noteLinkFailure(d.pair.Name, j.key, lerr)
		if b.hub != nil {
			b.hub.Publish(d.pair.Name, "error", api.ErrorData{Message: note})
		}
	default:
		note = lerr.Error()
		b.noteLinkFailure(d.pair.Name, j.key, lerr)
		if b.hub != nil {
			b.hub.Publish(d.pair.Name, "error", api.ErrorData{Message: note})
		}
	}
	q.finish(j, note)
	switch {
	case lerr == nil:
		b.onb.rules.onFirstSyncDone(d.pair.Name, j.key)
	case signIn == nil && note != stoppedByUser && note != stoppedByShutdown:
		b.onb.rules.onStopped(d.pair.Name, j.key, note)
	}
	d.dirs.bump()
	d.homesChanged()
	b.publishState(d)
}

// cancelLink drops a queued link or stops the running one.
func (b *daemonBackend) cancelLink(name, key string) (api.Pair, error) {
	d, err := b.lookup(name)
	if err != nil {
		return api.Pair{}, err
	}
	switch cj, dropped := d.checks.stop(key); {
	case cj != nil:
		d.links.forget(key) // a finished check's token must not be applied after the cancel
		if dropped && key != "" && !cj.existed {
			cj.m.AbandonCheck(key) // the folder the check made in the home folder
		}
		d.dirs.bump()
	case d.links.stop(key):
	default:
		return api.Pair{}, conflictErr("%s is not being checked or set up", linkLabel(key))
	}
	b.publishState(d)
	return b.pair(d), nil
}

// HomeFolderCancel stops the first link of a home folder (queued or running).
func (b *daemonBackend) HomeFolderCancel(ctx context.Context, name, folder string) (api.Pair, error) {
	return b.cancelLink(name, folder)
}

// HomeFilesCancel stops the first link of the files directly in the home folder.
func (b *daemonBackend) HomeFilesCancel(ctx context.Context, name string) (api.Pair, error) {
	return b.cancelLink(name, "")
}
