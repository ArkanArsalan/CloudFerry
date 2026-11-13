package main

import (
	"fmt"
	"time"

	"github.com/bezon/cloudferry/internal/engine"
	"github.com/bezon/cloudferry/internal/ipc"
	"github.com/bezon/cloudferry/internal/syncer"
)

// daemonBackend serves the API from the running pairs.
type daemonBackend struct{ ds []*pairDaemon }

func (b *daemonBackend) find(name string) *pairDaemon {
	for _, d := range b.ds {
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

func (b *daemonBackend) pair(d *pairDaemon) ipc.Pair {
	st := d.s.Status()
	d.sw.mu.Lock()
	linked, watchFail := d.sw.st.Linked, d.sw.watchFail
	d.sw.mu.Unlock()
	if watchFail != "" {
		st.Reason = watchFail
	}
	return ipc.Pair{
		Name: d.pair.Name, Local: d.pair.Local, Remote: dest(d.pair), Provider: d.pair.Provider,
		Linked: linked, Paused: st.Paused, State: string(st.State), Reason: st.Reason, Outcome: st.Outcome,
		LastSync: timePtr(st.LastSync), LastAttempt: timePtr(st.LastAttempt), NextRetry: timePtr(st.NextRetry),
		Pending: st.Pending, Conflicts: st.Conflicts, WouldDelete: st.WouldDelete,
		Skipped: d.w.Skipped(), Unreadable: d.w.Unreadable(),
	}
}

func (b *daemonBackend) Status() ipc.Status {
	st := ipc.Status{Pairs: []ipc.Pair{}}
	for _, d := range b.ds {
		st.Pairs = append(st.Pairs, b.pair(d))
	}
	return st
}

func (b *daemonBackend) Pair(name string) (ipc.Pair, bool) {
	d := b.find(name)
	if d == nil {
		return ipc.Pair{}, false
	}
	return b.pair(d), true
}

func (b *daemonBackend) lookup(name string) (*pairDaemon, error) {
	d := b.find(name)
	if d == nil {
		return nil, fmt.Errorf("%w: there is no running pair %q", ipc.ErrNotFound, name)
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
	case st.Paused:
		return fmt.Errorf("%w: pair %q is paused; resume it first", ipc.ErrConflict, name)
	case st.State == syncer.StateUnlinked:
		return fmt.Errorf("%w: pair %q is not linked yet (run cloudferry link %s)", ipc.ErrConflict, name, name)
	}
	d.s.SyncNow()
	return nil
}

// SyncAll asks every pair that is neither paused nor unlinked.
func (b *daemonBackend) SyncAll() {
	for _, d := range b.ds {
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

func (b *daemonBackend) Pause(name string) (ipc.Pair, error) {
	d, err := b.lookup(name)
	if err != nil {
		return ipc.Pair{}, err
	}
	if err := d.setPaused(true); err != nil {
		return ipc.Pair{}, err
	}
	d.s.Pause()
	return b.pair(d), nil
}

func (b *daemonBackend) Resume(name string) (ipc.Pair, error) {
	d, err := b.lookup(name)
	if err != nil {
		return ipc.Pair{}, err
	}
	if err := d.setPaused(false); err != nil {
		return ipc.Pair{}, err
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
	if st.Paused {
		return fmt.Errorf("%w: pair %q is paused; resume it first", ipc.ErrConflict, name)
	}
	if st.State != syncer.StateBlocked || st.Outcome != engine.DeleteGuard.String() {
		return fmt.Errorf("%w: pair %q is not blocked by the delete guard, so there is nothing to confirm. "+
			"It is only allowed after a sync was stopped for deleting too many files", ipc.ErrConflict, name)
	}
	d.s.ConfirmDeletes()
	d.s.SyncNow()
	return nil
}
