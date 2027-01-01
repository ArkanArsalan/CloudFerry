package syncer

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/journal"
	"github.com/ArkanArsalan/CloudFerry/internal/watcher"
)

// Engine runs one sync. Any engine.Engine satisfies it.
type Engine interface {
	Sync(ctx context.Context, req engine.Request) (engine.Result, error)
}

// Journal is the part of *journal.Journal the syncer needs.
type Journal interface {
	Append(journal.Entry) (uint64, error)
	Mark() uint64
	Ack(uint64) error
	PendingCount() int
}

// Config configures one pair's syncer.
type Config struct {
	Name         string
	Request      engine.Request // template; ForceDeletes must be false
	Debounce     time.Duration  // FR-4a
	MaxWait      time.Duration  // FR-4b
	PollInterval time.Duration  // FR-5a; 0 disables polling
	BackoffMin   time.Duration  // default 30s
	BackoffMax   time.Duration  // default 30m
	// AuthHelp is the provider's text for a sign-in problem; it is appended to
	// the Reason of the auth-required state (FR-22).
	AuthHelp string
	Linked   bool // first link done by the user; if false nothing ever syncs
	Paused   bool // start paused (the user paused the pair earlier)
	// DuplicateStop is the reason of a DuplicateNames stop that no run has
	// cleared yet. The pair starts blocked, with no start-up run: only a
	// user's sync tries again (that run acts on one of the two files).
	DuplicateStop string
	OnChange      func(Status) // optional; called on every state change, outside any lock
	// OnEvent is optional and called outside any lock. kind and data:
	// "state" Status (every state change); "progress" engine.Progress (at most
	// one per second); after a run: "transfer" and "conflict" engine.Transfer,
	// "sync" RunSummary (a run that completed), "error" string (a run that did not).
	OnEvent func(kind string, data any)
	// OnResult is optional and called, outside any lock, with every finished
	// run (err is the engine error, if any) before its events are emitted.
	OnResult func(res engine.Result, err error)
	// Repair restores rclone's listings after a NeedsRepair outcome (D-026).
	// nil means no automatic repair: such a pair is blocked at once.
	Repair func(ctx context.Context) error
	// OnPanic is optional: it gets a panic recovered inside this syncer (the
	// engine call, the state machine or the journal intake) and its stack, to log.
	OnPanic func(where string, v any, stack []byte)
}

// State is the pair state.
type State string

// Pair states.
const (
	StateUnlinked     State = "unlinked"
	StateIdle         State = "idle"
	StatePending      State = "pending"
	StateSyncing      State = "syncing"
	StateBackoff      State = "backoff"
	StateOffline      State = "offline"
	StateAuthRequired State = "auth-required"
	StateBlocked      State = "blocked"
	// StateAttention is shown while the pair is otherwise idle but one or
	// more folders (folder mode) are stopped by the delete guard or a missing
	// folder and wait for the user. The other folders keep syncing; Status
	// has the list and the reason reads "folder X needs you: ...".
	StateAttention State = "attention"
	// StateError is shown while the change journal cannot be written. It is
	// sticky: only a restart clears it. Syncing continues underneath.
	StateError State = "error"
	// StatePaused is what Status shows while the pair is paused (unless the
	// journal error is set). The state machine keeps its own state underneath.
	StatePaused State = "paused"
)

const maxConflicts = 100

// maxRepairs is how many repairs in a row (without an OK between) are tried.
const maxRepairs = 3

// Status is a snapshot of the pair.
type Status struct {
	Name                             string
	State                            State
	Paused                           bool
	Reason                           string
	Outcome                          string
	LastSync, LastAttempt, NextRetry time.Time
	Pending                          int
	Conflicts                        []string
	Skipped                          []string
	WouldDelete                      []string             // files a delete-guard abort would have deleted
	Blocked                          []engine.BlockedUnit // folders waiting for the user (StateAttention)
	Failures                         int
	// Recheck: the stop can be put right on either side, so the pair looks
	// again by itself while blocked.
	Recheck bool
}

// RunSummary is the data of the "sync" event: what one completed run did.
type RunSummary struct {
	Copied, Deleted, Renamed, Conflicts int
	Duration                            time.Duration
}

// progressInterval is the shortest time between two "progress" events.
const progressInterval = time.Second

type syncResult struct {
	mark uint64
	res  engine.Result
	err  error
}

// Syncer decides when to sync one pair and owns its state machine.
type Syncer struct {
	cfg    Config
	eng    Engine
	j      Journal
	events <-chan watcher.Event

	change  chan struct{} // cap 1: a journal append happened
	syncNow chan struct{} // cap 1: explicit user request
	linkCh  chan struct{} // cap 1: SetLinked
	done    chan syncResult

	mu sync.Mutex
	st Status
	// guardTripped: the current blocked state came from a DeleteGuard outcome.
	// confirm: a valid ConfirmDeletes is pending for the next SyncNow run.
	guardTripped bool
	confirm      bool
	// blocked: folders the last run left waiting for the user (outcome
	// PartlyBlocked), with the text for Status.Reason. Empty after any other
	// result. guardTripped is also true when one of them is a guard stop.
	blocked   []engine.BlockedUnit
	attention string
	// rechecked is the reason of the last stop that is looked at again, so that
	// it is reported once.
	rechecked string
	// journalErr is non-empty once an Append failed (other than for a path
	// encoding); Status then reports StateError with this text.
	journalErr string
	// crashed is non-empty once the state machine or the intake panicked: the
	// pair then stays stopped, in StateError, with this text.
	crashed string
	// paused: no new sync starts; events are still journaled.
	paused bool
	// unlinked: SetUnlinked was called after the start.
	unlinked bool
	// active: a sync is running. hold: a RunIdle callback is running and no
	// sync may start. idleWake is closed (and replaced) when either changes.
	active, hold bool
	idleWake     chan struct{}

	// State owned by the Run goroutine.
	running   bool
	dirty     bool      // changes seen since the current/last sync started
	followUp  bool      // SyncNow arrived during a sync
	first     time.Time // first change of the current burst
	last      time.Time // last change of the current burst
	pollAt    time.Time
	nextRetry time.Time
	repairs   int // repairs since the last OK
}

// New validates cfg and returns a Syncer. events is the watcher's channel.
func New(cfg Config, eng Engine, j Journal, events <-chan watcher.Event) (*Syncer, error) {
	if eng == nil || j == nil {
		return nil, errors.New("syncer: engine and journal are required")
	}
	if cfg.Request.ForceDeletes {
		return nil, errors.New("syncer: Request.ForceDeletes must be false in the template")
	}
	if cfg.BackoffMin <= 0 {
		cfg.BackoffMin = 30 * time.Second
	}
	if cfg.BackoffMax <= 0 {
		cfg.BackoffMax = 30 * time.Minute
	}
	if cfg.BackoffMax < cfg.BackoffMin {
		cfg.BackoffMax = cfg.BackoffMin
	}
	s := &Syncer{
		cfg: cfg, eng: eng, j: j, events: events,
		change:   make(chan struct{}, 1),
		syncNow:  make(chan struct{}, 1),
		linkCh:   make(chan struct{}, 1),
		done:     make(chan syncResult, 1),
		st:       Status{Name: cfg.Name, State: StateIdle},
		idleWake: make(chan struct{}),
	}
	s.paused = cfg.Paused
	if cfg.DuplicateStop != "" {
		s.st.State, s.st.Reason, s.st.Outcome = StateBlocked, cfg.DuplicateStop, engine.DuplicateNames.String()
	}
	if !cfg.Linked {
		s.st.State = StateUnlinked
		s.st.Reason = "not linked yet: run `cloudferry link`"
	}
	return s, nil
}

// SyncNow requests a sync (explicit user action). Non-blocking; coalesces.
func (s *Syncer) SyncNow() {
	select {
	case s.syncNow <- struct{}{}:
	default:
	}
}

// SetLinked switches a running, unlinked syncer to linked, in place: the
// first link was done (and recorded) by the caller. The Run goroutine does
// the switch and then starts the start-up sync (FR-6a). Does nothing for a
// syncer that is linked already.
func (s *Syncer) SetLinked() {
	select {
	case s.linkCh <- struct{}{}:
	default:
	}
}

// SetUnlinked makes a linked syncer stop syncing until SetLinked: its sync
// records were moved aside. Like SetDest it may only be called from inside a
// RunIdle callback.
func (s *Syncer) SetUnlinked() error {
	s.mu.Lock()
	if !s.hold {
		s.mu.Unlock()
		return errors.New("syncer: SetUnlinked must run inside RunIdle")
	}
	s.unlinked, s.confirm = true, false
	s.mu.Unlock()
	s.update(func(st *Status) { st.State, st.Reason = StateUnlinked, "not linked yet: run `cloudferry link`" })
	return nil
}

// RunIdle waits (bounded by ctx) until no sync is running, then runs f while
// no sync can start: the same single-flight guard as a sync, so f never races
// the engine (invariant I5). Afterwards it asks for a sync, unless the pair is
// paused; f runs also for a paused pair. Only one RunIdle runs at a time; the
// others wait. A SyncNow that arrives while f runs is absorbed by the single
// sync requested at the end.
func (s *Syncer) RunIdle(ctx context.Context, f func() error) error {
	for {
		s.mu.Lock()
		if !s.active && !s.hold {
			s.hold = true
			s.mu.Unlock()
			break
		}
		wake := s.idleWake
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wake:
		}
	}
	defer func() {
		s.mu.Lock()
		s.hold = false
		paused := s.paused
		s.wakeLocked()
		s.mu.Unlock()
		if !paused {
			s.SyncNow()
		}
	}()
	return f()
}

// SetDest changes the cloud side of every later sync. It may only be called
// from inside a RunIdle callback (no sync runs then, I5); otherwise it
// returns an error and changes nothing.
func (s *Syncer) SetDest(dest string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.hold {
		return errors.New("syncer: SetDest must run inside RunIdle")
	}
	s.cfg.Request.Dest = dest
	return nil
}

// SyncHeld runs one normal sync (the configured request, never forced: I4)
// and waits for its result. It may only be called from inside a RunIdle
// callback, so no other sync runs meanwhile (I5); otherwise it returns an
// error. It records the result like a normal run: OnResult, events, status
// and, on OK, the journal ack up to the mark taken before the call. It never
// changes the state of a pair that did not end OK (of a DuplicateNames run it
// keeps what was reported); RunIdle asks for a sync afterwards.
func (s *Syncer) SyncHeld(ctx context.Context) (engine.Result, error) {
	s.mu.Lock()
	held := s.hold
	s.mu.Unlock()
	if !held {
		return engine.Result{}, errors.New("syncer: SyncHeld must run inside RunIdle")
	}
	m := s.j.Mark()
	req := s.cfg.Request
	req.ForceDeletes = false
	req.OnProgress = s.throttledProgress(req.OnProgress)
	res, err := s.eng.Sync(ctx, req)
	outcome := "error"
	if err == nil {
		outcome = res.Outcome.String()
	}
	now := time.Now()
	s.update(func(st *Status) { st.LastAttempt, st.Outcome = now, outcome })
	reason := res.Message
	if err != nil {
		reason = err.Error()
	}
	if s.cfg.OnResult != nil {
		s.cfg.OnResult(res, err)
	}
	s.emitRun(syncResult{mark: m, res: res, err: err}, reason)
	if err == nil && res.Outcome == engine.DuplicateNames {
		s.update(func(st *Status) { st.addReport(res) })
	}
	if err == nil && res.Outcome == engine.OK {
		ackErr := s.j.Ack(m)
		s.update(func(st *Status) {
			st.Failures, st.LastSync, st.NextRetry = 0, now, time.Time{}
			st.addConflicts(res.Conflicts)
			if ackErr != nil {
				st.Reason = fmt.Sprintf("journal ack failed: %v", ackErr)
			}
		})
	}
	return res, err
}

// wakeLocked wakes the RunIdle callers that wait. s.mu must be held.
func (s *Syncer) wakeLocked() {
	close(s.idleWake)
	s.idleWake = make(chan struct{})
}

// confirmableLocked: the pair is blocked by a DeleteGuard outcome, or (folder
// mode) idle/pending with at least one folder stopped by the guard. s.mu held.
func (s *Syncer) confirmableLocked() bool {
	if !s.guardTripped {
		return false
	}
	switch s.st.State {
	case StateBlocked:
		return true
	case StateIdle, StatePending:
		return len(s.blocked) > 0
	}
	return false
}

// ConfirmDeletes records the user's confirmation of a delete-guard trip.
// It takes effect only while the pair is blocked by a DeleteGuard outcome
// (or has a folder the guard stopped, see confirmableLocked);
// otherwise (stale click, mid-sync, backoff...) it is ignored and records
// nothing. A valid confirmation makes the next SyncNow-started run, and only
// that one, use ForceDeletes (invariant I4). Automatic runs never do.
func (s *Syncer) ConfirmDeletes() {
	s.mu.Lock()
	if s.confirmableLocked() {
		s.confirm = true
	}
	s.mu.Unlock()
}

// Pause stops new syncs from starting; a running one finishes and changes
// keep being journaled. Allowed in every state, also for an unlinked pair.
func (s *Syncer) Pause() {
	s.mu.Lock()
	s.paused = true
	s.confirm = false // a pending delete confirmation must not survive a pause
	s.mu.Unlock()
	s.update(func(*Status) {})
}

// Resume leaves the paused state and asks for a sync (not for an unlinked
// pair, which never syncs). The state shown is then whatever the result
// logic says again.
func (s *Syncer) Resume() {
	s.mu.Lock()
	was := s.paused
	s.paused = false
	s.mu.Unlock()
	s.update(func(*Status) {})
	if was {
		s.SyncNow()
	}
}

// Status returns a snapshot; safe from any goroutine.
func (s *Syncer) Status() Status {
	s.mu.Lock()
	st := s.copyLocked()
	s.mu.Unlock()
	st.Pending = s.j.PendingCount()
	return st
}

func (s *Syncer) copyLocked() Status {
	st := s.st
	st.Paused = s.paused
	if s.crashed != "" {
		st.State, st.Reason = StateError, s.crashed
	} else if s.journalErr != "" {
		st.State, st.Reason = StateError, s.journalErr
	} else if s.paused {
		st.State = StatePaused
	} else if st.State == StateIdle && len(s.blocked) > 0 {
		st.State, st.Reason = StateAttention, s.attention
	}
	st.Blocked = append([]engine.BlockedUnit(nil), s.blocked...)
	st.Conflicts = append([]string(nil), s.st.Conflicts...)
	st.Skipped = append([]string(nil), s.st.Skipped...)
	st.WouldDelete = append([]string(nil), s.st.WouldDelete...)
	return st
}

// update mutates the status under the lock and reports it outside the lock.
func (s *Syncer) update(f func(*Status)) {
	s.mu.Lock()
	f(&s.st)
	st := s.copyLocked()
	s.mu.Unlock()
	st.Pending = s.j.PendingCount()
	if s.cfg.OnChange != nil {
		s.cfg.OnChange(st)
	}
	s.emit("state", st)
}

func (s *Syncer) emit(kind string, data any) {
	if s.cfg.OnEvent != nil {
		s.cfg.OnEvent(kind, data)
	}
}

// throttledProgress wraps the request's OnProgress so that "progress" events
// leave at most once per progressInterval. The engine may call from several goroutines.
func (s *Syncer) throttledProgress(orig func(engine.Progress)) func(engine.Progress) {
	if s.cfg.OnEvent == nil {
		return orig
	}
	var mu sync.Mutex
	var last time.Time
	return func(p engine.Progress) {
		if orig != nil {
			orig(p)
		}
		mu.Lock()
		due := time.Since(last) >= progressInterval
		if due {
			last = time.Now()
		}
		mu.Unlock()
		if due {
			s.emit("progress", p)
		}
	}
}

// emitRun reports what a finished run did. reason is the text for an "error" event.
func (s *Syncer) emitRun(r syncResult, reason string) {
	s.mu.Lock()
	again := r.err == nil && r.res.Recheck && s.rechecked == reason
	s.rechecked = ""
	if r.err == nil && r.res.Recheck {
		s.rechecked = reason
	}
	s.mu.Unlock()
	if s.cfg.OnEvent == nil {
		return
	}
	if r.err == nil {
		for _, t := range r.res.Transfers {
			s.emit("transfer", t)
			if t.Op == engine.OpConflict {
				s.emit("conflict", t)
			}
		}
		if r.res.Outcome == engine.OK {
			s.emit("sync", RunSummary{Copied: r.res.Copied, Deleted: r.res.Deleted, Renamed: r.res.Renamed,
				Conflicts: len(r.res.Conflicts), Duration: r.res.Duration})
			return
		}
	}
	if reason == "" {
		reason = "the sync did not complete"
	}
	if !again {
		s.emit("error", reason)
	}
}

func (s *Syncer) setState(state State, reason string) {
	s.update(func(st *Status) { st.State, st.Reason = state, reason })
}

// intake journals every watcher event. Each Append waits for an fsync, so it
// runs apart from the state machine.
func (s *Syncer) intake(ctx context.Context) {
	defer func() {
		if v := recover(); v != nil {
			s.crash("journal intake", v, debug.Stack())
		}
	}()
	for {
		var ev watcher.Event
		select {
		case <-ctx.Done():
			return
		case e, ok := <-s.events:
			if !ok {
				return
			}
			ev = e
		}
		entry := journal.Entry{Time: ev.Time, Op: journal.Op(ev.Op), Path: ev.Path, IsDir: ev.IsDir}
		_, err := s.j.Append(entry)
		if errors.Is(err, journal.ErrPathEncoding) {
			_, err = s.j.Append(journal.Entry{Time: ev.Time, Op: journal.OpOverflow})
		}
		if err != nil {
			s.mu.Lock()
			s.journalErr = "the change journal cannot be written: " + err.Error() + "; restart cloudferry"
			s.mu.Unlock()
			s.update(func(*Status) {})
		}
		select {
		case s.change <- struct{}{}:
		default:
		}
	}
}

// Run drives the state machine until ctx is cancelled. It returns nil.
func (s *Syncer) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); s.intake(ctx) }()
	defer wg.Wait()
	defer func() {
		// A panic stops this pair only; it stays in StateError until restart.
		if v := recover(); v != nil {
			s.crash("state machine", v, debug.Stack())
		}
	}()

	if s.cfg.Linked && s.cfg.DuplicateStop == "" {
		s.startSync(ctx, false) // FR-6a
	} else {
		s.update(func(*Status) {})
	}
	for {
		var timerC <-chan time.Time
		var timer *time.Timer
		if due, ok := s.nextDue(); ok {
			timer = time.NewTimer(time.Until(due))
			timerC = timer.C
		}
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			if s.running {
				<-s.done // the engine honours ctx
				s.endActive()
			}
			return nil
		case <-s.change:
			s.onChange()
		case <-s.linkCh:
			s.mu.Lock()
			again := s.unlinked
			s.unlinked = false
			s.mu.Unlock()
			if !s.cfg.Linked || again {
				s.cfg.Linked = true // only the Run goroutine reads it
				s.update(func(st *Status) { st.State, st.Reason = StateIdle, "" })
				if !s.running {
					s.startSync(ctx, false)
				}
			}
		case <-s.syncNow:
			if s.cfg.Linked {
				if s.running {
					s.followUp = true
				} else {
					s.startSync(ctx, true)
				}
			}
		case <-timerC:
			// Only the debounce timer of a pending pair is "caused by local
			// changes"; the poll, a backoff retry and every other start is a
			// full cycle (D-041).
			s.mu.Lock()
			targeted := s.st.State == StatePending
			s.mu.Unlock()
			s.startSyncMode(ctx, false, targeted)
		case r := <-s.done:
			s.running = false
			s.endActive()
			if ctx.Err() == nil {
				s.handleResult(ctx, r)
			}
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

// crash records a recovered panic: the pair shows an error and stays stopped.
func (s *Syncer) crash(where string, v any, stack []byte) {
	s.mu.Lock()
	if s.crashed == "" {
		s.crashed = fmt.Sprintf("internal error in the %s (%v): this folder is stopped until CloudFerry is restarted; please report it", where, v)
	}
	s.active = false
	s.mu.Unlock()
	if s.cfg.OnPanic != nil {
		s.cfg.OnPanic(where, v, stack)
	}
	func() {
		defer func() { _ = recover() }() // a callback that panicked once may panic again
		s.update(func(*Status) {})
	}()
}

// endActive records that the sync has ended.
func (s *Syncer) endActive() {
	s.mu.Lock()
	s.active = false
	s.wakeLocked()
	s.mu.Unlock()
}

// nextDue is when the timer should fire in the current state, if at all.
// Syncing, auth-required, blocked and unlinked never have a timer.
func (s *Syncer) nextDue() (time.Time, bool) {
	if s.running || !s.cfg.Linked {
		return time.Time{}, false
	}
	s.mu.Lock()
	state, paused, hold, recheck := s.st.State, s.paused, s.hold, s.st.Recheck
	s.mu.Unlock()
	if paused || hold { // after a hold, RunIdle asks for a sync
		return time.Time{}, false
	}
	if state == StateBlocked && recheck {
		state = StateIdle // it polls as an idle pair does
	}
	switch state {
	case StateIdle:
		if s.cfg.PollInterval <= 0 {
			return time.Time{}, false
		}
		return s.pollAt, true
	case StatePending:
		due := s.last.Add(s.cfg.Debounce)
		if s.cfg.MaxWait > 0 {
			if m := s.first.Add(s.cfg.MaxWait); m.Before(due) {
				due = m
			}
		}
		return due, true
	case StateBackoff, StateOffline:
		return s.nextRetry, true
	}
	return time.Time{}, false
}

// onChange handles "the journal grew".
func (s *Syncer) onChange() {
	now := time.Now()
	if s.first.IsZero() {
		s.first = now
	}
	s.last = now
	s.dirty = true
	if !s.cfg.Linked || s.running {
		s.update(func(*Status) {})
		return
	}
	s.mu.Lock()
	state := s.st.State
	recheck := state == StateBlocked && s.st.Recheck
	s.mu.Unlock()
	if state == StateIdle || recheck {
		s.setState(StatePending, "")
		return
	}
	s.update(func(*Status) {}) // pending, backoff, blocked...: just refresh the count
}

// startSync begins one engine call. The mark is taken before the call, so
// only entries written before it can be acknowledged afterwards.
// Only a run started from the SyncNow path (userStarted) can carry a pending
// confirmation into ForceDeletes; the confirmation is cleared by any start.
func (s *Syncer) startSync(ctx context.Context, userStarted bool) {
	s.startSyncMode(ctx, userStarted, false)
}

// snapshotter is the optional part of a Journal that lets a targeted run
// find out which paths changed. Without it every run is a full cycle.
type snapshotter interface {
	Snapshot() (uint64, []journal.Entry)
}

// onlyFor returns Request.Only for a run that covers the journal up to mark:
// the top-level folders ("" = root) named by ALL pending entries with
// Seq <= mark, sorted. nil means a full cycle: no entries to go by, an
// overflow entry, an entry without a path, or a journal that cannot be read.
// Acking up to mark after the run is correct because every entry up to the
// mark belongs to a unit in this set; the units engine runs a unit that is on
// and linked, and one that is off or unknown is not synced by design.
func onlyFor(j Journal, mark uint64) []string {
	sn, ok := j.(snapshotter)
	if !ok {
		return nil
	}
	_, pending := sn.Snapshot()
	set := map[string]bool{}
	for _, e := range pending {
		if e.Seq > mark {
			continue
		}
		if e.Op == journal.OpOverflow || e.Path == "" {
			return nil
		}
		for _, p := range []string{e.Path, e.OldPath} {
			if p == "" {
				continue
			}
			top, _, nested := strings.Cut(p, "/")
			if nested {
				set[top] = true
				continue
			}
			// Directly in the root: a root file, or a top-level folder
			// itself (created, removed, renamed; the type of a removed
			// entry is unknown), which is its own unit as well.
			set[""] = true
			if e.IsDir || e.Op == journal.OpRemove || e.Op == journal.OpRename {
				set[top] = true
			}
		}
	}
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// startSyncMode is startSync; targeted asks for a run limited to the units
// that contain changed paths. A user-started run is never targeted.
func (s *Syncer) startSyncMode(ctx context.Context, userStarted, targeted bool) {
	s.mu.Lock()
	unlinked := s.unlinked
	s.mu.Unlock()
	if unlinked {
		return
	}
	s.mu.Lock()
	if s.paused || s.hold {
		s.mu.Unlock()
		return
	}
	s.active = true // under the same lock RunIdle uses to take the hold
	s.mu.Unlock()
	m := s.j.Mark()
	req := s.cfg.Request
	req.Only = nil // only a targeted start below may set it
	req.OnProgress = s.throttledProgress(req.OnProgress)
	s.mu.Lock()
	req.ForceDeletes = userStarted && s.confirm && s.confirmableLocked()
	req.UserStarted = userStarted // a user run retries stopped folders; see engine.Request
	s.confirm = false
	s.mu.Unlock()
	if targeted && !userStarted && !req.ForceDeletes {
		req.Only = onlyFor(s.j, m)
	}

	s.running = true
	s.dirty, s.followUp = false, false
	s.first, s.last = time.Time{}, time.Time{}
	s.update(func(st *Status) { st.State, st.Reason, st.NextRetry = StateSyncing, "", time.Time{} })
	go func() {
		var res engine.Result
		var err error
		defer func() {
			// A panic in the engine is a failed run, retried with backoff.
			if v := recover(); v != nil {
				if s.cfg.OnPanic != nil {
					s.cfg.OnPanic("engine", v, debug.Stack())
				}
				res, err = engine.Result{}, fmt.Errorf("internal error in the sync engine: %v", v)
			}
			// Never blocks: done has room for one result and only one run is
			// in flight (s.running gates every start), so this goroutine ends
			// even if the Run loop crashed and nobody reads done any more.
			s.done <- syncResult{mark: m, res: res, err: err}
		}()
		res, err = s.eng.Sync(ctx, req)
	}()
}

func (s *Syncer) handleResult(ctx context.Context, r syncResult) {
	now := time.Now()
	s.pollAt = now.Add(s.cfg.PollInterval)
	followUp := s.followUp
	s.followUp = false
	s.mu.Lock()
	s.confirm = false
	s.guardTripped = r.err == nil && (r.res.Outcome == engine.DeleteGuard || guardUnit(r.res))
	s.blocked, s.attention = nil, ""
	if r.err == nil && r.res.Outcome == engine.PartlyBlocked {
		s.blocked, s.attention = append([]engine.BlockedUnit(nil), r.res.Blocked...), r.res.Message
	}
	s.mu.Unlock()
	outcome := "error"
	if r.err == nil {
		outcome = r.res.Outcome.String()
	}
	var wouldDelete []string
	if r.err == nil && (r.res.Outcome == engine.DeleteGuard || r.res.Outcome == engine.PartlyBlocked) {
		wouldDelete = append(wouldDelete, r.res.WouldDelete...)
	}
	recheck := r.err == nil && r.res.Recheck
	s.update(func(st *Status) {
		st.LastAttempt, st.Outcome, st.WouldDelete, st.Recheck = now, outcome, wouldDelete, recheck
	})

	reason := r.res.Message
	if r.err != nil {
		reason = r.err.Error()
	}
	if s.cfg.OnResult != nil {
		s.cfg.OnResult(r.res, r.err)
	}
	s.emitRun(r, reason)
	switch {
	case r.err != nil && (errors.Is(r.err, engine.ErrInnerMount) || errors.Is(r.err, engine.ErrCannotRun)):
		// Permanent: retrying cannot help (mount inside the folder, rclone
		// missing or not executable, invalid request).
		s.setState(StateBlocked, reason)
		return
	case r.err != nil:
		s.backoff(StateBackoff, reason)
	default:
		switch r.res.Outcome {
		case engine.OK:
			s.succeeded(r, true)
		case engine.PartlyBlocked:
			// I6: the run skipped or was stopped at some folders, and the
			// journal cannot say which entries belong to them, so NOTHING is
			// acknowledged. The entries stay pending until a run that ends
			// OK (every folder synced) acks up to its own mark. Pending is
			// only a count and a "pending" emblem: it starts no run, so it
			// cannot loop.
			s.succeeded(r, false)
		case engine.Retryable, engine.LockHeld, engine.Fatal, engine.KeyUnavailable:
			// Fatal is an unrecognised rclone failure (D-034): retry with
			// backoff and show rclone's text; the guards stay in force.
			s.backoff(StateBackoff, reason)
		case engine.Offline:
			s.backoff(StateOffline, reason)
		case engine.KeyMissing: // only a new sign-in helps: no backoff retries
			s.setState(StateAuthRequired, reason)
			return
		case engine.AuthRequired:
			if s.cfg.AuthHelp != "" {
				reason = strings.TrimSpace(reason + " " + s.cfg.AuthHelp)
			}
			s.setState(StateAuthRequired, reason)
			return
		case engine.NeedsRepair:
			if !s.tryRepair(ctx) {
				return
			}
		case engine.DuplicateNames:
			// Blocked like a delete-guard stop, but the run did its work:
			// keep what it reported (a Recheck stop did none: see addReport).
			s.update(func(st *Status) {
				st.State, st.Reason = StateBlocked, reason
				st.addReport(r.res)
			})
			if !recheck {
				return
			}
			if s.dirty { // changed during the run: perhaps the names were put right
				s.setState(StatePending, "")
			}
		default: // DeleteGuard, AccessCheckFailed, NeedsRelink, NotLinked, NeedsRepair, unknown
			s.setState(StateBlocked, reason)
			return
		}
	}
	// A SyncNow that arrived during the sync gets its follow-up, but never
	// after a blocked or auth-required outcome (handled above).
	if followUp && ctx.Err() == nil {
		s.startSync(ctx, false)
	}
}

// tryRepair handles a NeedsRepair outcome (D-026). It reports true when the
// state was left in backoff for a retry, and false when the pair was blocked.
// At most maxRepairs repairs happen in a row; an OK resets the count.
func (s *Syncer) tryRepair(ctx context.Context) bool {
	const relink = "rclone's state could not be repaired automatically: the pair needs to be linked again (cloudferry link)"
	if s.cfg.Repair == nil {
		s.setState(StateBlocked, "rclone needs repair after an interrupted run and automatic repair is not available: "+relink)
		return false
	}
	if s.repairs >= maxRepairs {
		s.setState(StateBlocked, fmt.Sprintf("rclone needed repair %d times in a row: %s", maxRepairs, relink))
		return false
	}
	s.repairs++
	if err := s.cfg.Repair(ctx); err != nil {
		s.setState(StateBlocked, "repair failed ("+err.Error()+"): "+relink)
		return false
	}
	s.backoff(StateBackoff, "repaired rclone state after an interrupted run, retrying")
	return true
}

// guardUnit reports whether a PartlyBlocked result holds a unit the delete guard stopped.
func guardUnit(res engine.Result) bool {
	if res.Outcome != engine.PartlyBlocked {
		return false
	}
	for _, b := range res.Blocked {
		if b.Outcome == engine.DeleteGuard {
			return true
		}
	}
	return false
}

// succeeded records a completed run. With ack it acknowledges exactly the
// entries that preceded this run's mark; without (PartlyBlocked) none.
func (s *Syncer) succeeded(r syncResult, ack bool) {
	now := time.Now()
	var ackErr error
	if ack {
		ackErr = s.j.Ack(r.mark)
	}
	s.repairs = 0
	s.update(func(st *Status) {
		st.Failures = 0
		st.LastSync = now
		st.NextRetry = time.Time{}
		st.addReport(r.res)
		st.State, st.Reason = StateIdle, ""
		if ackErr != nil {
			st.Reason = fmt.Sprintf("journal ack failed: %v", ackErr)
		}
	})
	if s.dirty {
		s.setState(StatePending, "")
		if ackErr != nil {
			s.update(func(st *Status) { st.Reason = fmt.Sprintf("journal ack failed: %v", ackErr) })
		}
	}
}

// addReport keeps what a run that did its work reported about files. A stop for
// two equal names that looks again by itself (Recheck) did not run: when it
// reports no skipped file, those of the last run stay listed. A run of folders
// in which others ran ends PartlyBlocked and replaces the list.
func (st *Status) addReport(res engine.Result) {
	stopped := res.Recheck && res.Outcome == engine.DuplicateNames
	if !stopped || len(res.Skipped) > 0 {
		st.Skipped = append([]string(nil), res.Skipped...)
	}
	st.addConflicts(res.Conflicts)
}

// addConflicts appends to Conflicts, keeping the latest maxConflicts.
func (st *Status) addConflicts(c []string) {
	st.Conflicts = append(st.Conflicts, c...)
	if n := len(st.Conflicts); n > maxConflicts {
		st.Conflicts = append([]string(nil), st.Conflicts[n-maxConflicts:]...)
	}
}

// backoff schedules a retry: BackoffMin doubling per consecutive failure,
// capped at BackoffMax.
func (s *Syncer) backoff(state State, reason string) {
	s.mu.Lock()
	n := s.st.Failures + 1
	s.mu.Unlock()
	d := s.cfg.BackoffMin
	for i := 1; i < n && d < s.cfg.BackoffMax; i++ {
		d *= 2
	}
	if d > s.cfg.BackoffMax {
		d = s.cfg.BackoffMax
	}
	s.nextRetry = time.Now().Add(d)
	s.update(func(st *Status) {
		st.State, st.Reason, st.Failures, st.NextRetry = state, reason, n, s.nextRetry
	})
}

// Unblock returns a pair that the delete guard blocked to the normal state,
// after the user switched off every folder the guard had stopped. It never
// confirms or forces anything: the confirmation is cleared, and the next sync
// (asked for by RunIdle, or the next poll) is a normal one with ForceDeletes
// false (invariant I4). It reports whether the pair was blocked by the guard.
func (s *Syncer) Unblock() bool {
	s.mu.Lock()
	if !s.confirmableLocked() {
		s.mu.Unlock()
		return false
	}
	partly := s.st.State != StateBlocked
	s.guardTripped, s.confirm = false, false
	if partly {
		// Folder mode: the pair itself was never blocked; only forget the list.
		s.blocked, s.attention = nil, ""
		s.mu.Unlock()
		s.update(func(*Status) {})
		return true
	}
	s.mu.Unlock()
	s.update(func(st *Status) { st.State, st.Reason, st.Outcome, st.WouldDelete = StateIdle, "", "", nil })
	return true
}

// GuardStopped reports whether the status says the delete guard stopped the
// pair, or (folder mode, StateAttention) at least one folder.
func (st Status) GuardStopped() bool {
	switch st.State {
	case StateBlocked:
		return st.Outcome == engine.DeleteGuard.String()
	case StateAttention:
		for _, b := range st.Blocked {
			if b.Outcome == engine.DeleteGuard {
				return true
			}
		}
	}
	return false
}
