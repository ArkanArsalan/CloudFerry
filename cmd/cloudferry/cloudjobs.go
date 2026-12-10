package main

// Transfers of the Cloud tab (FR-45): one at a time per pair, cancellable,
// kept in memory. A download is written to "<name>.part" and renamed when it
// is complete, so a stopped one leaves nothing; the .part files a stopped
// daemon left behind are recorded and removed at the next start. They are not
// syncs and take no sync lock.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
)

const (
	jobsKept    = 50
	openKeepFor = 7 * 24 * time.Hour
)

type cloudJob struct {
	job    api.CloudJob // guarded by cloudJobs.mu
	ctx    context.Context
	cancel context.CancelFunc
	run    func(*jobRun) error
}

type cloudJobs struct {
	mu      sync.Mutex
	list    []*cloudJob
	seq     int
	working bool
	closed  bool
	wg      sync.WaitGroup
}

// cancelAll stops every job: the sign-in or the account they were made for is going.
func (q *cloudJobs) cancelAll() {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.list {
		if j.cancel != nil {
			j.cancel()
		}
	}
}

// wait stops every job and returns when their files are cleaned up.
func (q *cloudJobs) wait() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.cancelAll()
	q.wg.Wait()
}

// add records j (done already if run is nil) and starts the worker if needed.
func (b *daemonBackend) addJob(d *pairDaemon, kind string, results []string, run func(*jobRun) error) (api.CloudJob, error) {
	q := &d.jobs
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return api.CloudJob{}, fmt.Errorf("%w: CloudFerry is stopping", api.ErrUnavailable)
	}
	q.seq++
	j := &cloudJob{run: run, job: api.CloudJob{ID: strconv.Itoa(q.seq), Kind: kind, State: api.JobDone, Results: results}}
	if j.job.Results == nil {
		j.job.Results = []string{}
	}
	if run != nil {
		j.job.State = api.JobQueued
		j.ctx, j.cancel = context.WithCancel(b.onb.ctx)
	}
	finished := 0
	for i := len(q.list) - 1; i >= 0; i-- {
		if s := q.list[i].job.State; s != api.JobQueued && s != api.JobRunning {
			if finished++; finished >= jobsKept {
				q.list = slices.Delete(q.list, i, i+1)
			}
		}
	}
	q.list = append(q.list, j)
	if run != nil && !q.working {
		q.working = true
		q.wg.Add(1)
		go b.work(d)
	}
	return j.snapshot(), nil
}

func (j *cloudJob) snapshot() api.CloudJob {
	out := j.job
	out.Results = slices.Clone(j.job.Results)
	return out
}

func (b *daemonBackend) work(d *pairDaemon) {
	q := &d.jobs
	defer q.wg.Done()
	for {
		q.mu.Lock()
		i := slices.IndexFunc(q.list, func(j *cloudJob) bool { return j.job.State == api.JobQueued })
		if i < 0 {
			q.working = false
			q.mu.Unlock()
			return
		}
		j := q.list[i]
		q.mu.Unlock()
		r := &jobRun{b: b, d: d, j: j}
		r.update(func(c *api.CloudJob) { c.State = api.JobRunning })
		var err error
		if j.ctx.Err() == nil {
			err = runRecovered(func() error { return j.run(r) }, b.onb.log, d.pair.Name, "cloud transfer")
		}
		cancelled := j.ctx.Err() != nil
		if err != nil && !cancelled {
			err = b.signInError(d, err)
		}
		r.update(func(c *api.CloudJob) {
			c.Current = ""
			switch {
			case cancelled:
				c.State = api.JobCancelled
			case err != nil:
				c.State, c.Error = api.JobFailed, err.Error()
			default:
				c.State = api.JobDone
			}
		})
		j.cancel()
	}
}

// jobRun is what a running job reports to.
type jobRun struct {
	b *daemonBackend
	d *pairDaemon
	j *cloudJob
}

func (r *jobRun) update(f func(*api.CloudJob)) {
	r.d.jobs.mu.Lock()
	f(&r.j.job)
	c := r.j.snapshot()
	r.d.jobs.mu.Unlock()
	if r.b.hub != nil {
		r.b.hub.Publish(r.d.pair.Name, "progress", api.ProgressData{Bytes: c.BytesDone, TotalBytes: c.BytesTotal,
			Transfers: c.FilesDone, File: c.Current, Phase: "transfer", Job: c.ID})
	}
}

// copy runs one transfer of files files and size bytes, on top of what the job already did.
func (r *jobRun) copy(src, dst string, o rclonecmd.CopyOpts, files int, size int64) error {
	r.d.jobs.mu.Lock()
	bytes0, files0 := r.j.job.BytesDone, r.j.job.FilesDone
	r.d.jobs.mu.Unlock()
	err := r.b.onb.a.runner.Copy(r.j.ctx, src, dst, o, func(t rclonecmd.Transfer) {
		r.update(func(c *api.CloudJob) {
			c.BytesDone, c.FilesDone, c.Current = bytes0+min(t.Bytes, size), files0+min(t.Files, files), t.Current
		})
	})
	if err == nil {
		r.update(func(c *api.CloudJob) { c.BytesDone, c.FilesDone = bytes0+size, files0+files })
	}
	return err
}

func (r *jobRun) addResult(p string) {
	r.update(func(c *api.CloudJob) { c.Results = append(c.Results, p) })
}

// CloudStartJob checks the request and queues the transfer.
func (b *daemonBackend) CloudStartJob(ctx context.Context, name string, req api.CloudJobRequest) (_ api.CloudJob, err error) {
	defer b.signInResult(name, &err)
	if err := checkConflict(req.Conflict); err != nil {
		return api.CloudJob{}, err
	}
	s, err := b.cloudAccess(name)
	if err != nil {
		return api.CloudJob{}, err
	}
	switch req.Kind {
	case api.JobOpen:
		return b.openJob(ctx, s, req)
	case api.JobDownload:
		return b.downloadJob(ctx, s, req)
	case api.JobUpload:
		return b.uploadJob(ctx, s, req)
	case api.JobCopy:
		return b.copyJob(ctx, s, req)
	}
	return api.CloudJob{}, badRequest("unknown kind %q", req.Kind)
}

func (b *daemonBackend) CloudJobs(name string) ([]api.CloudJob, error) {
	d, err := b.lookup(name)
	if err != nil {
		return nil, err
	}
	d.jobs.mu.Lock()
	defer d.jobs.mu.Unlock()
	out := []api.CloudJob{}
	for _, j := range d.jobs.list {
		out = append(out, j.snapshot())
	}
	return out, nil
}

func (b *daemonBackend) CloudCancelJob(name, id string) error {
	d, err := b.lookup(name)
	if err != nil {
		return err
	}
	d.jobs.mu.Lock()
	defer d.jobs.mu.Unlock()
	for _, j := range d.jobs.list {
		if j.job.ID != id {
			continue
		}
		if j.cancel != nil {
			j.cancel()
		}
		if j.job.State == api.JobQueued {
			j.job.State = api.JobCancelled
		}
		return nil
	}
	return fmt.Errorf("%w: there is no transfer %q", api.ErrNotFound, id)
}

// syncedCopy is the existing local file that is the synced copy of rel, or "".
func syncedCopy(s cloudScope, rel string) string {
	p, ok := s.localPath(rel, false)
	if !ok {
		return ""
	}
	if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	return p
}

// openJob gives a local path for every file: the synced copy, or a copy in the
// cache (cloudedits.go).
func (b *daemonBackend) openJob(ctx context.Context, s cloudScope, req api.CloudJobRequest) (api.CloudJob, error) {
	srcs, err := b.cloudSources(ctx, s, req.Paths)
	if err != nil {
		return api.CloudJob{}, err
	}
	results := []string{}
	var fetch []cloudSource
	for _, src := range srcs {
		if src.isDir {
			return api.CloudJob{}, badRequest("%q is a folder", src.rel)
		}
		if local := syncedCopy(s, src.rel); local != "" {
			results = append(results, local)
		} else {
			fetch = append(fetch, src)
		}
	}
	if len(fetch) == 0 {
		return b.addJob(s.d, api.JobOpen, results, nil)
	}
	return b.addJob(s.d, api.JobOpen, results, func(r *jobRun) error {
		r.update(func(c *api.CloudJob) {
			c.FilesTotal = len(fetch)
			for _, src := range fetch {
				c.BytesTotal += src.size
			}
		})
		for _, src := range fetch {
			p, err := b.fetchToCache(r, s, src)
			if err != nil {
				return err
			}
			r.addResult(p)
		}
		return nil
	})
}

func (b *daemonBackend) fetchToCache(r *jobRun, s cloudScope, src cloudSource) (string, error) {
	if b.openDir == "" {
		return "", fmt.Errorf("%w: there is no cache directory for opened files", api.ErrUnavailable)
	}
	b.recordAccount(r.j.ctx, s)
	rec := editRecordFor(s, src)
	dir := filepath.Join(b.openDir, s.p.Name, rec.id())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	_ = os.Chtimes(dir, time.Time{}, time.Now()) // pruned a week after the last open
	final := filepath.Join(dir, src.name)
	if b.keepsCopy(dir, final) { // the user's changes: open them, never fetch over them
		r.update(func(c *api.CloudJob) { c.BytesDone += src.size; c.FilesDone++ })
		return final, nil
	}
	part, err := createPart(final, false)
	if err != nil {
		return "", err
	}
	defer os.Remove(part) // a no-op once renamed
	done, err := b.recordPart(part)
	if err != nil {
		return "", err
	}
	defer done()
	if err := r.copy(s.p.Remote+":"+src.rel, part, rclonecmd.CopyOpts{}, 1, src.size); err != nil {
		return "", err
	}
	return final, b.installCopy(part, dir, final, rec)
}

// recordPart notes an unfinished download; call done when it is gone.
func (b *daemonBackend) recordPart(part string) (done func(), err error) {
	if err := os.MkdirAll(b.partsDir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(b.partsDir, "part-*")
	if err != nil {
		return nil, err
	}
	_, err = f.WriteString(part)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return nil, err
	}
	return func() { os.Remove(f.Name()) }, nil
}

// removeLeftoverParts removes the downloads a stopped daemon did not finish.
// Only recorded paths that end in ".part" are touched.
func removeLeftoverParts(records string) {
	ents, _ := os.ReadDir(records)
	for _, e := range ents {
		rec := filepath.Join(records, e.Name())
		if b, err := os.ReadFile(rec); err == nil {
			if p := string(b); filepath.IsAbs(p) && strings.HasSuffix(p, ".part") {
				_ = os.RemoveAll(p)
			}
		}
		_ = os.Remove(rec)
	}
}

// localTaken are the folded names in a folder of this computer.
func localTaken(dir string) (map[string]bool, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	for _, e := range ents {
		taken[foldName(e.Name())] = true
	}
	return taken, nil
}

// downloadJob saves files and folders into a folder of this computer.
func (b *daemonBackend) downloadJob(ctx context.Context, s cloudScope, req api.CloudJobRequest) (api.CloudJob, error) {
	dest := filepath.Clean(req.Dest)
	if !filepath.IsAbs(req.Dest) {
		return api.CloudJob{}, badRequest("the destination must be an absolute folder")
	}
	if fi, err := os.Stat(dest); err != nil || !fi.IsDir() {
		return api.CloudJob{}, badRequest("the folder %q does not exist", dest)
	}
	srcs, err := b.cloudSources(ctx, s, req.Paths)
	if err != nil {
		return api.CloudJob{}, err
	}
	taken, err := localTaken(dest)
	if err != nil {
		return api.CloudJob{}, err
	}
	if _, err := freeNames(taken, srcs, req.Conflict); err != nil {
		return api.CloudJob{}, err
	}
	return b.addJob(s.d, api.JobDownload, nil, func(r *jobRun) error {
		taken, err := localTaken(dest) // it may have changed while queued
		if err != nil {
			return err
		}
		names, err := freeNames(taken, srcs, req.Conflict)
		if err != nil {
			return err
		}
		files, sizes := make([]int, len(srcs)), make([]int64, len(srcs))
		for i, src := range srcs {
			if names[i] == "" {
				continue
			}
			if files[i], sizes[i], err = b.treeSize(r.j.ctx, s, src); err != nil {
				return err
			}
			r.update(func(c *api.CloudJob) { c.FilesTotal += files[i]; c.BytesTotal += sizes[i] })
		}
		for i, src := range srcs {
			if names[i] == "" {
				continue
			}
			final := filepath.Join(dest, names[i])
			if err := b.download(r, s, src, final, files[i], sizes[i]); err != nil {
				return err
			}
			r.addResult(final)
		}
		return nil
	})
}

// download fetches src into a new .part beside final and then puts it in place
// without ever replacing anything.
func (b *daemonBackend) download(r *jobRun, s cloudScope, src cloudSource, final string, files int, size int64) error {
	part, err := createPart(final, src.isDir)
	if err != nil {
		return err
	}
	defer os.RemoveAll(part) // only what createPart made; a no-op once renamed
	done, err := b.recordPart(part)
	if err != nil {
		return err
	}
	defer done()
	if err := r.copy(s.p.Remote+":"+src.rel, part, rclonecmd.CopyOpts{Dir: src.isDir}, files, size); err != nil {
		return err
	}
	return placeNew(part, final, src.isDir)
}

// createPart makes a new, empty "<final>.part" (or a numbered one if that name is the user's).
func createPart(final string, isDir bool) (string, error) {
	dir, base := filepath.Split(final)
	if len(base) > 200 { // no room for a suffix, here or in rclone's own temporary name
		base = cutName(base, 100)
	}
	for n := 0; ; n++ {
		p := dir + base + ".part"
		if n > 0 {
			p = dir + base + " (" + strconv.Itoa(n) + ").part"
		}
		var err error
		if isDir {
			err = os.Mkdir(p, 0o755)
		} else {
			var f *os.File
			if f, err = os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644); err == nil {
				err = f.Close()
			}
		}
		if err == nil {
			return p, nil
		}
		if !errors.Is(err, fs.ErrExist) || n > 100 {
			return "", err
		}
	}
}

// placeNew renames part to final and refuses to replace what is there.
func placeNew(part, final string, isDir bool) error {
	exists := fmt.Errorf("%w: %q appeared meanwhile; nothing was replaced", api.ErrExists, final)
	if !isDir {
		err := os.Link(part, final) // fails if final exists
		if err == nil {
			return os.Remove(part)
		}
		if errors.Is(err, fs.ErrExist) {
			return exists
		}
		// a filesystem without hard links: check, then rename
	}
	if _, err := os.Lstat(final); !errors.Is(err, fs.ErrNotExist) {
		return exists
	}
	return os.Rename(part, final)
}
