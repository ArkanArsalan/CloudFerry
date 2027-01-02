package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/journal"
	"github.com/ArkanArsalan/CloudFerry/internal/syncer"
)

const syncSynopsis = "cloudferry sync [--confirm-deletes] [--config file] [pair]"

// checkConfirmDeletes allows a forced run only for a pair whose state file
// says it is blocked by the delete guard (invariant I4).
func checkConfirmDeletes(pair string, st pairState) error {
	if !guardBlocked(st) {
		return fmt.Errorf("pair %q is not blocked by the delete guard, so --confirm-deletes does not apply. "+
			"It is only allowed after a sync was stopped for deleting too many files (see \"cloudferry status %s\")", pair, pair)
	}
	return nil
}

// syncViaDaemon is "sync" (and "sync --confirm-deletes") against a running daemon.
func syncViaDaemon(cl *api.Client, h api.Health, rest []string, confirm bool, stdout, stderr io.Writer) int {
	var err error
	switch {
	case confirm:
		if err = cl.ConfirmDeletes(rest[0]); err == nil {
			fmt.Fprintf(stdout, "confirmed: the running CloudFerry (PID %d) runs one sync for pair %q that may pass the delete guard\n", h.PID, rest[0])
		}
	case len(rest) == 1:
		if err = cl.Sync(rest[0]); err == nil {
			fmt.Fprintf(stdout, "asked the running CloudFerry (PID %d) to sync pair %q now\n", h.PID, rest[0])
		}
	default:
		if err = cl.SyncAll(); err == nil {
			fmt.Fprintf(stdout, "asked the running CloudFerry (PID %d) to sync now\n", h.PID)
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry sync: %v\n", err)
		return 1
	}
	return 0
}

func cmdSync(args []string, stdout, stderr io.Writer) int {
	fs, cfgFlag := cmdFlags("sync")
	confirm := fs.Bool("confirm-deletes", false, "run one sync that is allowed to pass the delete guard (only for a pair it blocked)")
	rest, code, done := parseArgs(fs, "sync", syncSynopsis, args, 0, 1, stdout, stderr)
	if done {
		return code
	}
	if *confirm && len(rest) != 1 {
		fmt.Fprintf(stderr, "cloudferry sync: --confirm-deletes needs exactly one pair name\nUsage: %s\n", syncSynopsis)
		return 2
	}
	if err := mayRun(); err != nil {
		fmt.Fprintf(stderr, "cloudferry sync: %v\n", err)
		return 1
	}
	s, code := loadSetup("sync", *cfgFlag, stderr)
	if s == nil {
		return code
	}
	pairs := s.cfg.Pairs
	named := len(rest) == 1
	if named {
		p, err := s.pair(rest[0])
		if err != nil {
			fmt.Fprintf(stderr, "cloudferry sync: %v\n", err)
			return 1
		}
		pairs = []config.Pair{p}
	}
	// A running daemon does the work through its API (FR-19).
	cl := &api.Client{SocketPath: api.SocketPath(s.env.Dirs.Runtime)}
	if h, err := cl.Health(); err == nil {
		return syncViaDaemon(cl, h, rest, *confirm, stdout, stderr)
	} else if !errors.Is(err, api.ErrNoDaemon) {
		fmt.Fprintf(stderr, "cloudferry sync: the running CloudFerry does not answer properly: %v\n", err)
		return 1
	}
	ctx, cancel := signalContext()
	defer cancel()
	a, err := s.newApp(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry sync: %v\n", err)
		return 1
	}

	ignoreSyncSignal() // before any lock: see cmdLink
	var free []config.Pair
	var daemons []int // PIDs of daemons holding a pair's lock
	for _, p := range pairs {
		lock, err := lockPair(s.env.Dirs.Runtime, p.Name, "sync")
		var le *lockedError
		switch {
		case errors.As(err, &le):
			if le.Role != "" && le.Role != "run" {
				fmt.Fprintf(stderr, "cloudferry sync: a one-time %s for pair %s is running right now; try again when it has finished\n", le.Role, p.Name)
				return 1
			}
			daemons = append(daemons, le.PID)
			continue
		case err != nil:
			fmt.Fprintf(stderr, "cloudferry sync: %v\n", err)
			return 1
		}
		defer lock.Release()
		free = append(free, p)
	}

	failed, synced := 0, 0
	if len(daemons) > 0 {
		// A daemon holds the lock but its API did not answer above: an older
		// cloudferry, or one that is just starting or stopping.
		fmt.Fprintf(stderr, "cloudferry sync: a running CloudFerry (PID %d) is using this pair but does not answer on its socket; try again in a moment, or restart it"+restartHow+"\n", daemons[0])
		return 1
	}
	for _, p := range free {
		switch syncOne(ctx, a, p, named, *confirm, stdout, stderr) {
		case syncOK:
			synced++
		case syncSkipped:
		default:
			failed++
		}
	}
	if failed == 0 && synced == 0 {
		fmt.Fprintln(stderr, "cloudferry sync: no linked pair to sync. Run \"cloudferry link <pair>\" first.")
		return 1
	}
	if failed > 0 {
		return 1
	}
	return 0
}

type syncResult int

const (
	syncOK syncResult = iota
	syncFailed
	syncSkipped // not linked, in an all-pairs run
)

// syncOne runs ONE sync of one pair directly (no daemon). The caller holds
// the pair's lock.
func syncOne(ctx context.Context, a *app, p config.Pair, named, confirm bool, stdout, stderr io.Writer) syncResult {
	local, problems := a.checkPair(p)
	if problems != nil {
		refuse(stderr, p.Name, problems)
		return syncFailed
	}
	pp := a.paths(p.Name)
	if p.HomeMode { // same preparation as the daemon: never a whole-mode run on ~ (D-048)
		if err := initHomeMode(pp); err != nil {
			fmt.Fprintf(stderr, "cloudferry sync: pair %q: %v\n", p.Name, err)
			return syncFailed
		}
	}
	st, err := readState(pp.State)
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry sync: %v\n", err)
		return syncFailed
	}
	if !st.Linked {
		if !named {
			fmt.Fprintf(stdout, "skipping pair %q: not linked yet (run cloudferry link %s)\n", p.Name, p.Name)
			return syncSkipped
		}
		fmt.Fprintf(stderr, "cloudferry sync: pair %q is not linked yet: run cloudferry link %s\n", p.Name, p.Name)
		return syncFailed
	}
	if confirm {
		if err := checkConfirmDeletes(p.Name, st); err != nil {
			fmt.Fprintf(stderr, "cloudferry sync: %v\n", err)
			return syncFailed
		}
	}
	if err := pp.prepare(p, true); err != nil {
		fmt.Fprintf(stderr, "cloudferry sync: %v\n", err)
		return syncFailed
	}
	j, err := journal.Open(pp.Journal)
	if err != nil {
		fmt.Fprintf(stderr, "cloudferry sync: cannot open the change journal of pair %q: %v\n", p.Name, err)
		return syncFailed
	}
	defer j.Close()

	if st, err := readState(pp.State); err == nil && st.CloudMove != nil {
		fmt.Fprintf(stderr, "cloudferry sync: %s\n", st.CloudMove.note())
		return syncFailed
	}
	req := a.request(p, local, pp)
	req.ForceDeletes = confirm // one user-confirmed run (I4); never set otherwise
	req.UserStarted = true     // a run typed by the user retries stopped folders (guarded)
	m := j.Mark()              // only entries written before the run may be acknowledged
	fmt.Fprintf(stdout, "Syncing %q (%s <-> %s) ...\n", p.Name, local, dest(p))
	res, err := a.eng().Sync(ctx, req)
	if err == nil && res.Outcome == engine.NeedsRepair {
		// D-026: one repair and one more run, only for a covered rclone version.
		if ok, ver := a.repairSupported(ctx); !ok {
			fmt.Fprintf(stdout, "rclone needs repair after an interrupted sync, but automatic repair is off for rclone version %q.\n", ver)
		} else if rerr := a.eng().RepairListings(pp.WorkDir); rerr != nil {
			fmt.Fprintf(stdout, "rclone needs repair after an interrupted sync, but the repair failed: %v\n", rerr)
		} else {
			fmt.Fprintln(stdout, "repaired rclone state after an interrupted run; syncing once more ...")
			req.ForceDeletes = false // the retry never carries the force flag (D-034)
			res, err = a.eng().Sync(ctx, req)
		}
	}
	if err == nil && res.Outcome == engine.OK {
		if ackErr := j.Ack(m); ackErr != nil {
			fmt.Fprintf(stderr, "warning: could not acknowledge the journal: %v\n", ackErr)
		}
	}
	st.Status = oneShotStatus(st.Status, p.Name, res, err, j.PendingCount(), time.Now())
	if werr := writeState(pp.State, st); werr != nil {
		fmt.Fprintf(stderr, "warning: could not write the state file: %v\n", werr)
	}

	switch {
	case err != nil:
		fmt.Fprintf(stderr, "cloudferry sync: pair %q: the sync could not run: %v\n", p.Name, err)
		return syncFailed
	case res.Outcome != engine.OK:
		what, said := failureText(res, p.Name, p.MaxDeletePercent)
		fmt.Fprintf(stderr, "cloudferry sync: pair %q: %s\n", p.Name, what)
		if said != "" {
			fmt.Fprintf(stderr, "  rclone said: %s\n", said)
		}
		if res.Outcome == engine.DuplicateNames { // the run did its work before it stopped
			printFileNotes(stdout, res)
			for _, s := range res.Skipped {
				fmt.Fprintf(stdout, "  skipped: %s\n", s)
			}
		}
		return syncFailed
	}
	fmt.Fprintf(stdout, "pair %q is in sync: %d copied, %d deleted (moved to the trash), %d renamed.\n", p.Name, res.Copied, res.Deleted, res.Renamed)
	printFileNotes(stdout, res)
	return syncOK
}

// printFileNotes lists the files a run replaced and the conflicts it kept.
func printFileNotes(w io.Writer, res engine.Result) {
	for _, t := range res.Transfers {
		if t.Op == engine.OpReplaced {
			fmt.Fprintf(w, "  replaced by the newer version %s: %s (the older one is in the trash)\n", sideName(t.Winner), t.Path)
		}
	}
	for _, c := range res.Conflicts {
		fmt.Fprintf(w, "  conflict (both versions kept): %s\n", c)
	}
}

// oneShotStatus turns the result of a direct run into the status recorded in
// the state file, with the same state mapping as the syncer.
func oneShotStatus(prev *syncer.Status, name string, res engine.Result, err error, pending int, now time.Time) *syncer.Status {
	st := syncer.Status{Name: name}
	if prev != nil {
		st = *prev
		st.Conflicts = append([]string(nil), prev.Conflicts...)
	}
	st.LastAttempt, st.Pending, st.Recheck = now, pending, err == nil && res.Recheck
	st.State, st.Reason, st.Outcome = syncer.StateBackoff, "", "error"
	if err != nil {
		st.Reason = err.Error()
		if errors.Is(err, engine.ErrInnerMount) || errors.Is(err, engine.ErrCannotRun) {
			st.State = syncer.StateBlocked
		}
		return &st
	}
	st.Outcome, st.Reason = res.Outcome.String(), res.Message
	st.WouldDelete = nil
	st.Blocked = nil
	if res.Outcome == engine.PartlyBlocked {
		st.Blocked = append([]engine.BlockedUnit(nil), res.Blocked...)
	}
	if res.Outcome == engine.DeleteGuard || res.Outcome == engine.PartlyBlocked {
		st.WouldDelete = append([]string(nil), res.WouldDelete...)
	}
	// Both did their work, except a stop that looks again by itself (Recheck):
	// it did not run, so its lack of skipped files says nothing.
	if res.Outcome == engine.OK || res.Outcome == engine.DuplicateNames {
		if !(res.Recheck && res.Outcome == engine.DuplicateNames) || len(res.Skipped) > 0 {
			st.Skipped = append([]string(nil), res.Skipped...)
		}
		st.Conflicts = append(st.Conflicts, res.Conflicts...)
		if n := len(st.Conflicts); n > 100 {
			st.Conflicts = append([]string(nil), st.Conflicts[n-100:]...)
		}
	}
	switch res.Outcome {
	case engine.OK:
		st.State, st.Reason, st.LastSync, st.NextRetry = syncer.StateIdle, "", now, time.Time{}
	case engine.Retryable, engine.LockHeld, engine.Fatal, engine.KeyUnavailable:
		st.State = syncer.StateBackoff
	case engine.Offline:
		st.State = syncer.StateOffline
	case engine.PartlyBlocked:
		st.State = syncer.StateAttention
	case engine.AuthRequired, engine.KeyMissing:
		st.State = syncer.StateAuthRequired
	default:
		st.State = syncer.StateBlocked
	}
	return &st
}
