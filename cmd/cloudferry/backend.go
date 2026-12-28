package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/history"
	"github.com/ArkanArsalan/CloudFerry/internal/ipc"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
	"github.com/ArkanArsalan/CloudFerry/internal/syncer"
	"github.com/ArkanArsalan/CloudFerry/internal/trash"
)

// daemonBackend serves the API from the running pairs.
type daemonBackend struct {
	mu         sync.RWMutex // guards ds and cfg: the daemon adds pairs while it runs
	ds         []*pairDaemon
	onb        *onboarder // nil: the setup endpoints answer "unavailable"
	hub        *ipc.Hub
	hist       *history.DB                                         // nil when the history store could not be opened
	check      func(config.Pair) (local string, problems []string) // the pair safety check (app.checkPair)
	homeCheck  func(workDir, name string) (string, error)          // the home folder path check (app.checkHome)
	cfg        *config.Config                                      // the loaded config (GET /v1/config)
	path       string                                              // its file
	sizes      *sizeCache                                          // home folder sizes (D-048)
	cloudSizes *sizeCache                                          // cloud folder sizes (quick check, D-049 d)
	sink       *eventSink                                          // logs and history; may be nil
	startup    *startupSwitch                                      // start at login (FR-42)
	logins     browserLogins                                       // the one browser sign-in (FR-43)
	openDir    string                                              // tracked copies of opened cloud files (cloudedits.go)
	partsDir   string                                              // records of unfinished downloads
	editMu     sync.Mutex                                          // guards the copies in openDir and their records
	deletes    deleteTokens                                        // delete previews waiting for a confirmation
	moveMu     sync.Mutex                                          // one cloud rename or move at a time
}

func (b *daemonBackend) Events() *ipc.Hub { return b.hub }

// list is a snapshot of the running pairs.
func (b *daemonBackend) list() []*pairDaemon {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return append([]*pairDaemon(nil), b.ds...)
}

func (b *daemonBackend) find(name string) *pairDaemon {
	for _, d := range b.list() {
		if d.pair.Name == name {
			return d
		}
	}
	return nil
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	u := t.UTC()
	return &u
}

func (b *daemonBackend) pair(d *pairDaemon) api.Pair { return pairOf(d) }

// pairOf is the API view of one pair.
func pairOf(d *pairDaemon) api.Pair {
	st := d.s.Status()
	d.sw.mu.Lock()
	linked, watchFail, authOK, signedOut := d.sw.st.Linked, d.sw.watchFail, d.sw.st.authOK(), d.sw.st.SignedOut
	moveNote, signOutNote, fail := d.sw.st.CloudMove.note(), d.sw.signOutNote, d.sw.authFail
	unchecked := d.sw.st.Unchecked
	keyState, conf := d.sw.st, d.sw.rcloneConf
	d.sw.mu.Unlock()
	p := d.pairSnap()
	if fail != nil {
		st.State, st.Outcome, st.Reason = syncer.StateAuthRequired, fail.outcome.String(), fail.reason
	}
	if unchecked && !d.signingIn.Load() { // a sign-in did not finish
		st.State, st.Outcome, st.Reason = syncer.StateAuthRequired, "", unfinishedSignInReason
	}
	if signedOut { // D-053: the sign-in expired state, with its own reason
		st.State, st.Outcome, st.Reason = syncer.StateAuthRequired, "", signedOutText(p.Provider)
		if signOutNote != "" {
			st.Reason = signOutNote
		}
	}
	if watchFail != "" {
		st.Reason = watchFail
	}
	if msg := d.links.summary(); msg != "" { // a first link is queued or runs (linkjobs.go)
		st.State, st.Reason = syncer.StateSyncing, msg
	}
	var webURL, label, flow string
	if pr, ok := provider.Get(p.Provider); ok {
		webURL, label, flow = pr.WebURL(p.RemotePath), pr.Label(), pr.AuthFlow()
	}
	return api.Pair{
		Name: d.pair.Name, Local: d.pair.Local, Remote: dest(p), Provider: p.Provider, ProviderLabel: label, AuthFlow: flow,
		Linked: linked, HomeMode: d.pair.HomeMode, Paused: st.Paused, State: string(st.State), Reason: st.Reason, Outcome: st.Outcome,
		LastSync: timePtr(st.LastSync), LastAttempt: timePtr(st.LastAttempt), NextRetry: timePtr(st.NextRetry),
		Pending: st.Pending, Conflicts: st.Conflicts, WouldDelete: st.WouldDelete,
		Skipped: d.w.Skipped(), Unreadable: d.w.Unreadable(), WebURL: webURL, AuthHelp: authHelp(p), AuthAgeDays: authAgeDays(authOK, time.Now()),
		SignedOut:   signedOut,
		OwnKey:      p.Provider == "gdrive" && p.OwnRemote && ownKeyShown(keyState, conf),
		CanSignIn:   canSignIn(p),
		CloudFolder: p.RemotePath, CloudFolderNote: moveNote,
	}
}

func (b *daemonBackend) Status() api.Status {
	st := api.Status{Pairs: []api.Pair{}}
	for _, d := range b.list() {
		st.Pairs = append(st.Pairs, b.pair(d))
	}
	st.SetupNeeded = len(st.Pairs) == 0
	return st
}

func (b *daemonBackend) Pair(name string) (api.Pair, bool) {
	d := b.find(name)
	if d == nil {
		return api.Pair{}, false
	}
	return b.pair(d), true
}

func (b *daemonBackend) lookup(name string) (*pairDaemon, error) {
	d := b.find(name)
	if d == nil {
		return nil, fmt.Errorf("%w: there is no running pair %q", api.ErrNotFound, name)
	}
	return d, nil
}

func (b *daemonBackend) SyncNow(name string) error {
	d, err := b.lookup(name)
	if err != nil {
		return err
	}
	st := d.s.Status()
	switch {
	case d.isSignedOut():
		return signedOutErr(name)
	case st.Paused:
		return fmt.Errorf("%w: pair %q is paused; resume it first", api.ErrConflict, name)
	case st.State == syncer.StateUnlinked:
		return fmt.Errorf("%w: pair %q is not linked yet (run cloudferry link %s)", api.ErrConflict, name, name)
	}
	d.s.SyncNow()
	return nil
}

// SyncAll asks every pair that is neither paused nor unlinked.
func (b *daemonBackend) SyncAll() {
	for _, d := range b.list() {
		_ = b.SyncNow(d.pair.Name)
	}
}

// setPaused records the flag in the pair's state file; it fails (and nothing
// changes) if the file cannot be written, so a pause never silently fails to
// survive a restart.
func (d *pairDaemon) setPaused(paused bool) error {
	d.sw.mu.Lock()
	defer d.sw.mu.Unlock()
	old := d.sw.st.Paused
	d.sw.st.Paused = paused
	if err := d.sw.write(d.s.Status()); err != nil {
		d.sw.st.Paused = old
		return fmt.Errorf("cannot save the paused state: %w", err)
	}
	return nil
}

func (b *daemonBackend) Pause(name string) (api.Pair, error) {
	d, err := b.lookup(name)
	if err != nil {
		return api.Pair{}, err
	}
	if err := d.setPaused(true); err != nil {
		return api.Pair{}, err
	}
	d.s.Pause()
	return b.pair(d), nil
}

func (b *daemonBackend) Resume(name string) (api.Pair, error) {
	d, err := b.lookup(name)
	if err != nil {
		return api.Pair{}, err
	}
	if d.isSignedOut() {
		return api.Pair{}, signedOutErr(name)
	}
	if note := d.moveNote(); note != "" { // D-054: never sync while a rename is unresolved
		return api.Pair{}, conflictErr("%s", note)
	}
	if err := d.setPaused(false); err != nil {
		return api.Pair{}, err
	}
	d.s.Resume()
	return b.pair(d), nil
}

// ConfirmDeletes allows one forced sync, only for a pair the delete guard
// stopped (invariant I4). The syncer applies the force exactly once, and only
// to the run started by SyncNow.
func (b *daemonBackend) ConfirmDeletes(name string) error {
	d, err := b.lookup(name)
	if err != nil {
		return err
	}
	st := d.s.Status()
	if d.isSignedOut() {
		return signedOutErr(name)
	}
	if st.Paused {
		return fmt.Errorf("%w: pair %q is paused; resume it first", api.ErrConflict, name)
	}
	if !st.GuardStopped() {
		return fmt.Errorf("%w: pair %q is not blocked by the delete guard, so there is nothing to confirm. "+
			"It is only allowed after a sync was stopped for deleting too many files", api.ErrConflict, name)
	}
	d.s.ConfirmDeletes()
	d.s.SyncNow()
	return nil
}

func (b *daemonBackend) History(f history.Filter) ([]history.Entry, int64, error) {
	if b.hist == nil {
		return nil, 0, fmt.Errorf("%w: the history store could not be opened (see the daemon log)", api.ErrUnavailable)
	}
	return b.hist.Query(f)
}

// selected returns the pair named name, or all pairs if name is "".
func (b *daemonBackend) selected(name string) ([]*pairDaemon, error) {
	if name == "" {
		return b.list(), nil
	}
	d, err := b.lookup(name)
	if err != nil {
		return nil, err
	}
	return []*pairDaemon{d}, nil
}

// maxConflictPages bounds how much history is read to find existing conflict copies.
const maxConflictPages = 4

// Conflicts lists the recorded conflicts whose copy still exists in the
// pair's local folder, newest first. The newest history entry of a copy
// decides: a later "resolved" entry (kept both) hides it.
func (b *daemonBackend) Conflicts(pair string) ([]api.Conflict, error) {
	ds, err := b.selected(pair)
	if err != nil {
		return nil, err
	}
	if b.hist == nil {
		return nil, fmt.Errorf("%w: the history store could not be opened (see the daemon log)", api.ErrUnavailable)
	}
	var out []api.Conflict
	for _, d := range ds {
		seen := map[string]bool{} // copy paths already decided by a newer entry
		var before int64
		for page := 0; page < maxConflictPages; page++ {
			es, next, err := b.hist.Query(history.Filter{Pair: d.pair.Name, Kind: history.KindConflict, Before: before, Limit: history.MaxLimit})
			if err != nil {
				return nil, err
			}
			for _, e := range es {
				if e.Op == opResolved { // Path is the copy
					seen[e.Path] = true
					continue
				}
				if strings.HasPrefix(e.Op, opReplacedPrefix) { // a newer version replaced an older one; there is no copy
					continue
				}
				if e.Message == "" || seen[e.Message] || !filepath.IsLocal(filepath.FromSlash(e.Message)) {
					continue
				}
				seen[e.Message] = true
				cfi, err := os.Lstat(d.absOf(e.Message))
				if err != nil {
					continue
				}
				c := api.Conflict{Pair: d.pair.Name, Path: e.Path, Copy: e.Message, Time: e.Time, CopySize: cfi.Size(), CopyMTime: timePtr(cfi.ModTime())}
				if e.Path != "" && filepath.IsLocal(filepath.FromSlash(e.Path)) {
					if ofi, err := os.Lstat(d.absOf(e.Path)); err == nil {
						c.OriginalSize, c.OriginalMTime = ofi.Size(), timePtr(ofi.ModTime())
					}
				}
				out = append(out, c)
			}
			if next == 0 {
				break
			}
			before = next
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out, nil
}

func (b *daemonBackend) Trash(pair string) ([]api.TrashItem, error) {
	ds, err := b.selected(pair)
	if err != nil {
		return nil, err
	}
	var out []api.TrashItem
	for _, d := range ds {
		items, err := trash.Trash{Root: d.trashRoot}.List()
		if err != nil {
			return nil, fmt.Errorf("pair %s: %w", d.pair.Name, err)
		}
		for _, it := range items {
			out = append(out, api.TrashItem{Pair: d.pair.Name, RunID: it.RunID, RunTime: it.RunTime.UTC(), Path: it.Path, Size: it.Size})
		}
	}
	return out, nil
}

// RestoreTrash follows the rules of "cloudferry trash restore": the pair must
// pass the safety check, and the file is never overwritten.
func (b *daemonBackend) RestoreTrash(pair, runID, path string) (string, error) {
	d, err := b.lookup(pair)
	if err != nil {
		return "", err
	}
	if b.check == nil {
		return "", fmt.Errorf("%w: restoring is not available", api.ErrUnavailable)
	}
	local, problems := b.check(d.pairSnap())
	if problems != nil {
		return "", fmt.Errorf("%w: pair %q is refused: %s", api.ErrConflict, pair, strings.Join(problems, "; "))
	}
	tr := trash.Trash{Root: d.trashRoot}
	items, err := tr.List()
	if err != nil {
		return "", err
	}
	for _, it := range items {
		if it.RunID == runID && it.Path == path {
			root, err := restoreRoot(d.trashRoot, d.workDir, local, it, b.homeCheck) // a home folder's file goes back there
			if err != nil {
				return "", fmt.Errorf("%w: %v", api.ErrConflict, err)
			}
			return tr.Restore(it, root)
		}
	}
	return "", fmt.Errorf("%w: there is no file %q in run %s of pair %s", api.ErrNotFound, path, runID, pair)
}

// eventSink turns the syncers' events into API events and history entries.
type eventSink struct {
	hub  *ipc.Hub
	hist *history.DB // may be nil
	log  *slog.Logger

	mu    sync.Mutex
	state map[string]stateMark

	q       chan history.Entry // history writes; never blocks a syncer
	drops   atomic.Int64
	dropLog atomic.Int64 // unix nanos of the last drop log
	done    chan struct{}
}

const historyQueue = 1000

type stateMark struct {
	key string
	at  time.Time
}

// stateInterval limits "state" events that only change counters (pending).
const stateInterval = time.Second

func newEventSink(hub *ipc.Hub, hist *history.DB, log *slog.Logger) *eventSink {
	return &eventSink{hub: hub, hist: hist, log: log, state: map[string]stateMark{},
		q: make(chan history.Entry, historyQueue), done: make(chan struct{})}
}

// start runs the history worker. It stops when ctx ends, after writing what
// is queued (for at most 2 seconds). wait blocks until it has stopped.
func (s *eventSink) start(ctx context.Context) {
	go func() {
		defer close(s.done)
		for {
			select {
			case e := <-s.q:
				s.write(e)
			case <-ctx.Done():
				deadline := time.After(2 * time.Second)
				for {
					select {
					case e := <-s.q:
						s.write(e)
					case <-deadline:
						return
					default:
						return
					}
				}
			}
		}
	}()
}

func (s *eventSink) wait() { <-s.done }

func (s *eventSink) write(e history.Entry) {
	if err := s.hist.Add(e); err != nil {
		s.log.Warn("cannot write to the history", "pair", e.Pair, "error", err.Error())
	}
}

// store queues a history entry. It never blocks: when the queue is full the
// entry is dropped and counted (logged at most once a minute).
func (s *eventSink) store(e history.Entry) {
	if s.hist == nil {
		return
	}
	select {
	case s.q <- e:
	default:
		n := s.drops.Add(1)
		now := time.Now().UnixNano()
		last := s.dropLog.Load()
		if now-last >= int64(time.Minute) && s.dropLog.CompareAndSwap(last, now) {
			s.log.Warn("the history is too slow; entries dropped", "dropped_total", n)
		}
	}
}

// handler returns the syncer.Config.OnEvent of one pair; pair is its API view.
func (s *eventSink) handler(name string, pair func() api.Pair) func(kind string, data any) {
	return func(kind string, data any) {
		now := time.Now()
		switch v := data.(type) {
		case syncer.Status:
			p := pair()
			key := fmt.Sprintf("%s|%s|%s|%v|%d", p.State, p.Reason, p.Outcome, p.Paused, len(p.Conflicts))
			s.mu.Lock()
			last := s.state[name]
			publish := last.key != key || now.Sub(last.at) >= stateInterval
			if publish {
				s.state[name] = stateMark{key, now}
			}
			s.mu.Unlock()
			if publish {
				s.hub.Publish(name, "state", p)
			}
		case engine.Progress:
			s.hub.Publish(name, "progress", api.ProgressData{Bytes: v.Bytes, TotalBytes: v.TotalBytes, Transfers: v.Transfers, File: v.CurrentFile})
		case engine.Transfer:
			if kind == "conflict" {
				s.hub.Publish(name, "conflict", api.ConflictData{Path: v.Path, Copy: v.Copy})
				s.store(history.Entry{Time: now, Pair: name, Kind: history.KindConflict, Path: v.Path, Message: v.Copy})
				return
			}
			if v.Op == engine.OpReplaced {
				op := replacedOp(v.Winner)
				s.hub.Publish(name, "transfer", api.TransferData{Op: op, Path: v.Path})
				s.store(replacedEntry(now, name, v.Path, v.Winner))
				return
			}
			s.hub.Publish(name, "transfer", api.TransferData{Op: v.Op, Path: v.Path})
			if v.Op != engine.OpConflict { // a conflict is stored as its own entry
				s.store(history.Entry{Time: now, Pair: name, Kind: history.KindTransfer, Op: v.Op, Path: v.Path})
			}
		case syncer.RunSummary:
			s.store(history.Entry{Time: now, Pair: name, Kind: history.KindSync,
				Message: fmt.Sprintf("%d copied, %d deleted, %d conflicts, %s", v.Copied, v.Deleted, v.Conflicts, v.Duration.Round(time.Millisecond))})
		case string:
			s.hub.Publish(name, "error", api.ErrorData{Message: v})
			s.store(history.Entry{Time: now, Pair: name, Kind: history.KindError, Message: v})
		}
	}
}
